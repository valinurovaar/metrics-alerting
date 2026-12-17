// Command agent periodically collects Go runtime and host metrics and sends
// compressed JSON batches to the metrics server with optional encryption and
// HMAC signatures.
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"os"
	"os/signal"
	"syscall"

	"metrics-alerting/internal/agent"
	"metrics-alerting/internal/buildinfo"
	"metrics-alerting/internal/config"
	"metrics-alerting/internal/encryption"
)

// Build metadata can be populated by the linker using -ldflags -X.
var (
	buildVersion string
	buildDate    string
	buildCommit  string
)

func main() {
	buildinfo.Print(buildVersion, buildDate, buildCommit)

	cfg, err := config.ParseAgent(os.Args[1:], os.Getenv, os.Stderr)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		log.Fatalf("cannot load agent configuration: %v", err)
	}

	a := agent.New(cfg.Address)
	a.SetKey(cfg.Key)
	if cfg.CryptoKey != "" {
		publicKey, err := encryption.LoadPublicKey(cfg.CryptoKey)
		if err != nil {
			log.Fatalf("cannot load public encryption key: %v", err)
		}
		a.SetCryptoKey(publicKey)
	}

	a.SetReportInterval(cfg.ReportInterval)
	a.SetPollInterval(cfg.PollInterval)
	a.SetRateLimit(cfg.RateLimit)

	log.Printf(
		"Starting metrics agent, server: %s, report interval: %s, poll interval: %s, rate limit: %d",
		cfg.Address,
		cfg.ReportInterval,
		cfg.PollInterval,
		cfg.RateLimit,
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-stop
		log.Println("Agent: shutting down gracefully...")
		cancel()
	}()

	a.Run(ctx)
}
