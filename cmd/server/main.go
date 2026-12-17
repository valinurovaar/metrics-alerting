// Command server runs the metrics HTTP API with in-memory, file-backed, or
// PostgreSQL storage, optional request decryption, HMAC signatures, and audit
// delivery.
package main

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	_ "github.com/lib/pq"
	"go.uber.org/zap"

	"metrics-alerting/internal/audit"
	"metrics-alerting/internal/buildinfo"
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

	addr := flag.String("a", "localhost:8080", "HTTP server address")

	storeInterval := flag.Int(
		"i",
		300,
		"Store interval in seconds. 0 means synchronous write after every update",
	)

	fileStoragePath := flag.String(
		"f",
		"",
		"File storage path",
	)

	restore := flag.Bool(
		"r",
		false,
		"Restore saved metrics from file on start",
	)
	databaseDSN := flag.String("d", "", "PostgreSQL database connection string")
	key := flag.String("k", "", "Key for signing request and response bodies")
	cryptoKeyPath := flag.String("crypto-key", "", "Path to the RSA private key PEM file for request decryption")
	var auditSettings auditConfig
	auditSettings.registerFlags(flag.CommandLine)

	flag.Parse()
	auditSettings.applyEnv()

	if envAddr := os.Getenv("ADDRESS"); envAddr != "" {
		*addr = envAddr
	}

	if envStoreInterval := os.Getenv("STORE_INTERVAL"); envStoreInterval != "" {
		if value, err := strconv.Atoi(envStoreInterval); err == nil {
			*storeInterval = value
		} else {
			log.Printf(
				"invalid STORE_INTERVAL %q, using current value %d",
				envStoreInterval,
				*storeInterval,
			)
		}
	}

	if envFileStoragePath := os.Getenv("FILE_STORAGE_PATH"); envFileStoragePath != "" {
		*fileStoragePath = envFileStoragePath
	}

	if envRestore := os.Getenv("RESTORE"); envRestore != "" {
		if value, err := strconv.ParseBool(envRestore); err == nil {
			*restore = value
		} else {
			log.Printf(
				"invalid RESTORE %q, using current value %t",
				envRestore,
				*restore,
			)
		}
	}

	if envDatabaseDSN := os.Getenv("DATABASE_DSN"); envDatabaseDSN != "" {
		*databaseDSN = envDatabaseDSN
	}
	if envKey := os.Getenv("KEY"); envKey != "" {
		*key = envKey
	}
	if envCryptoKey := os.Getenv("CRYPTO_KEY"); envCryptoKey != "" {
		*cryptoKeyPath = envCryptoKey
	}

	var (
		database *sql.DB
		stor     storage.Storage
		memStore *storage.MemStorage
	)

	if *databaseDSN != "" {
		var err error
		database, err = sql.Open("postgres", *databaseDSN)
		if err != nil {
			log.Fatalf("cannot initialize database connection: %v", err)
		}

		if err := migrations.Up(*databaseDSN); err != nil {
			log.Fatalf("cannot apply database migrations: %v", err)
		}

		stor = storage.NewPostgresStorage(database)
	} else if *fileStoragePath != "" {
		var err error
		memStore, err = storage.NewPersistentMemStorage(storage.PersistenceConfig{
			FilePath:      *fileStoragePath,
			Restore:       *restore,
			StoreInterval: time.Duration(*storeInterval) * time.Second,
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
	if *cryptoKeyPath != "" {
		privateKey, err = encryption.LoadPrivateKey(*cryptoKeyPath)
		if err != nil {
			logger.Fatal("cannot load private encryption key", zap.Error(err))
		}
	}

	var auditObservers []audit.Observer
	if auditSettings.URL != "" {
		observer, err := audit.NewHTTPObserver(auditSettings.URL)
		if err != nil {
			logger.Fatal("cannot initialize HTTP audit receiver", zap.Error(err))
		}
		auditObservers = append(auditObservers, observer)
	}
	if auditSettings.File != "" {
		observer, err := audit.NewFileObserver(auditSettings.File)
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
	metricsServer.SetKey(*key)
	metricsServer.SetCryptoKey(privateKey)
	if len(auditObservers) > 0 {
		metricsServer.SetAuditor(audit.NewDispatcher(auditObservers...))
	}
	requestContext, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	srv := &http.Server{
		Addr:    *addr,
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
		logger.Info("Starting metrics server", zap.String("address", *addr))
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
