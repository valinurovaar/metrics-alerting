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
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	_ "github.com/lib/pq"
	"go.uber.org/zap"

	"metrics-alerting/internal/audit"
	"metrics-alerting/internal/buildinfo"
	"metrics-alerting/internal/config"
	"metrics-alerting/internal/encryption"
	"metrics-alerting/internal/handler"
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

	var (
		database *sql.DB
		stor     storage.Storage
		memStore *storage.MemStorage
	)

	if cfg.DatabaseDSN != "" {
		var err error
		database, err = sql.Open("postgres", cfg.DatabaseDSN)
		if err != nil {
			log.Fatalf("cannot initialize database connection: %v", err)
		}

		if err := migrations.Up(cfg.DatabaseDSN); err != nil {
			log.Fatalf("cannot apply database migrations: %v", err)
		}

		stor = storage.NewPostgresStorage(database)
	} else if cfg.StoreFile != "" {
		var err error
		memStore, err = storage.NewPersistentMemStorage(storage.PersistenceConfig{
			FilePath:      cfg.StoreFile,
			Restore:       cfg.Restore,
			StoreInterval: cfg.StoreInterval,
		})
		if err != nil {
			log.Fatalf("cannot initialize file storage: %v", err)
		}
		stor = memStore
	} else {
		memStore = storage.NewMemStorage()
		stor = memStore
	}

	logger, err := zap.NewProduction()
	if err != nil {
		log.Fatalf("cannot initialize logger: %v", err)
	}
	defer logger.Sync()
	var privateKey *rsa.PrivateKey
	if cfg.CryptoKey != "" {
		privateKey, err = encryption.LoadPrivateKey(cfg.CryptoKey)
		if err != nil {
			logger.Fatal("cannot load private encryption key", zap.Error(err))
		}
	}

	var auditObservers []audit.Observer
	if cfg.AuditURL != "" {
		observer, err := audit.NewHTTPObserver(cfg.AuditURL)
		if err != nil {
			logger.Fatal("cannot initialize HTTP audit receiver", zap.Error(err))
		}
		auditObservers = append(auditObservers, observer)
	}
	if cfg.AuditFile != "" {
		observer, err := audit.NewFileObserver(cfg.AuditFile)
		if err != nil {
			logger.Fatal("cannot initialize file audit receiver", zap.Error(err))
		}
		defer func() {
			if err := observer.Close(); err != nil {
				logger.Error("cannot close audit file", zap.Error(err))
			}
		}()
		auditObservers = append(auditObservers, observer)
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
	requestContext, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	srv := &http.Server{
		Addr:    cfg.Address,
		Handler: metricsServer.Routes(),
		BaseContext: func(net.Listener) context.Context {
			return requestContext
		},
		ReadTimeout:  10 * time.Second,
		WriteTimeout: 10 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		logger.Info("Starting metrics server", zap.String("address", cfg.Address))
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Fatal("Server failed to start", zap.Error(err))
		}
	}()

	<-quit
	logger.Info("Shutting down server...")
	cancelRequests()

	shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancelShutdown()

	if err := srv.Shutdown(shutdownContext); err != nil {
		logger.Error("Server forced to shutdown", zap.Error(err))
	}

	if memStore != nil {
		memStore.Close()
	}
	if database != nil {
		if err := database.Close(); err != nil {
			logger.Error("cannot close database connection", zap.Error(err))
		}
	}

	logger.Info("Server exited properly")
}
