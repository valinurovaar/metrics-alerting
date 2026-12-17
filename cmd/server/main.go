// Command server runs the metrics HTTP API with in-memory, file-backed, or
// PostgreSQL storage, optional request decryption, HMAC signatures, and audit
// delivery.
package main

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	_ "github.com/lib/pq"
	"go.uber.org/zap"

	"metrics-alerting/internal/audit"
	"metrics-alerting/internal/buildinfo"
	"metrics-alerting/internal/config"
	"metrics-alerting/internal/encryption"
	"metrics-alerting/internal/handler"
	"metrics-alerting/internal/shutdown"
	"metrics-alerting/internal/storage"
	"metrics-alerting/migrations"
)

// Build metadata can be populated by the linker using -ldflags -X.
var (
	buildVersion string
	buildDate    string
	buildCommit  string
)

func main() {
	buildinfo.Print(buildVersion, buildDate, buildCommit)

	cfg, err := config.ParseServer(os.Args[1:], os.Getenv, os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		log.Fatalf("cannot load server configuration: %v", err)
	}
	logger, err := zap.NewProduction()
	if err != nil {
		log.Fatalf("cannot initialize logger: %v", err)
	}

	ctx, stop := shutdown.NotifyContext(context.Background())
	defer stop()
	if err := runServer(ctx, cfg, logger); err != nil {
		logger.Error("Server stopped with errors", zap.Error(err))
		_ = logger.Sync()
		log.Fatalf("cannot complete server lifecycle: %v", err)
	}
	logger.Info("Server exited properly")
	_ = logger.Sync()
}

// runServer keeps storage and audit receivers available until the HTTP server
// has finished every active handler. Key, audit, and listener initialization
// precede storage creation so their failures cannot overwrite an existing
// snapshot. Persistence and close errors are returned to the caller.
func runServer(ctx context.Context, cfg config.Server, logger *zap.Logger) (result error) {
	var (
		database  *sql.DB
		stor      storage.Storage
		memStore  *storage.MemStorage
		auditFile *audit.FileObserver
	)
	defer func() {
		if memStore != nil {
			if err := memStore.Close(); err != nil {
				result = errors.Join(result, fmt.Errorf("save final metrics snapshot: %w", err))
			}
		}
		if auditFile != nil {
			if err := auditFile.Close(); err != nil {
				result = errors.Join(result, fmt.Errorf("close audit file: %w", err))
			}
		}
		if database != nil {
			if err := database.Close(); err != nil {
				result = errors.Join(result, fmt.Errorf("close database connection: %w", err))
			}
		}
	}()

	var privateKey *rsa.PrivateKey
	if cfg.CryptoKey != "" {
		var err error
		privateKey, err = encryption.LoadPrivateKey(cfg.CryptoKey)
		if err != nil {
			return fmt.Errorf("load private encryption key: %w", err)
		}
	}

	var auditObservers []audit.Observer
	if cfg.AuditURL != "" {
		observer, err := audit.NewHTTPObserver(cfg.AuditURL)
		if err != nil {
			return fmt.Errorf("initialize HTTP audit receiver: %w", err)
		}
		auditObservers = append(auditObservers, observer)
	}
	if cfg.AuditFile != "" {
		var err error
		auditFile, err = audit.NewFileObserver(cfg.AuditFile)
		if err != nil {
			return fmt.Errorf("initialize file audit receiver: %w", err)
		}
		auditObservers = append(auditObservers, auditFile)
	}
	address := cfg.Address
	if address == "" {
		address = ":http"
	}
	listener, err := net.Listen("tcp", address)
	if err != nil {
		return fmt.Errorf("listen HTTP: %w", err)
	}
	defer listener.Close()

	if cfg.DatabaseDSN != "" {
		database, err = sql.Open("postgres", cfg.DatabaseDSN)
		if err != nil {
			return fmt.Errorf("initialize database connection: %w", err)
		}

		if err := migrations.Up(cfg.DatabaseDSN); err != nil {
			return fmt.Errorf("apply database migrations: %w", err)
		}

		stor = storage.NewPostgresStorage(database)
	} else if cfg.StoreFile != "" {
		memStore, err = storage.NewPersistentMemStorage(storage.PersistenceConfig{
			FilePath:      cfg.StoreFile,
			Restore:       cfg.Restore,
			StoreInterval: cfg.StoreInterval,
		})
		if err != nil {
			return fmt.Errorf("initialize file storage: %w", err)
		}
		stor = memStore
	} else {
		memStore = storage.NewMemStorage()
		stor = memStore
	}

	metricsServer := handler.NewMetricsServer(stor, logger)
	if database != nil {
		metricsServer = handler.NewMetricsServer(stor, logger, database)
	}
	metricsServer.SetKey(cfg.Key)
	metricsServer.SetCryptoKey(privateKey)
	if len(auditObservers) > 0 {
		metricsServer.SetAuditor(audit.NewDispatcher(auditObservers...))
	}
	srv := &http.Server{
		Addr:         cfg.Address,
		Handler:      metricsServer.Routes(),
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	logger.Info("Starting metrics server", zap.String("address", cfg.Address))
	return serveUntilShutdown(ctx, srv, func() error { return srv.Serve(listener) })
}
