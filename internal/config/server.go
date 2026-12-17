package config

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"
)

// Server contains the resolved settings for the metrics server.
type Server struct {
	Address       string
	Restore       bool
	StoreInterval time.Duration
	StoreFile     string
	DatabaseDSN   string
	Key           string
	CryptoKey     string
	AuditFile     string
	AuditURL      string
}

// serverLayer uses pointers to distinguish absent settings from zero values.
type serverLayer struct {
	Address       *string   `json:"address"`
	Restore       *bool     `json:"restore"`
	StoreInterval *duration `json:"store_interval"`
	StoreFile     *string   `json:"store_file"`
	DatabaseDSN   *string   `json:"database_dsn"`
	Key           *string   `json:"key"`
	CryptoKey     *string   `json:"crypto_key"`
	AuditFile     *string   `json:"audit_file"`
	AuditURL      *string   `json:"audit_url"`
}

// ParseServer resolves settings from defaults, JSON, explicit flags and the
// environment, in increasing order of priority. JSON durations use Go duration
// strings. The -i flag and STORE_INTERVAL use integer seconds. STORE_FILE
// overrides FILE_STORAGE_PATH when both are nonempty.
func ParseServer(args []string, getenv func(string) string, output io.Writer) (Server, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if output == nil {
		output = io.Discard
	}
	defaults := serverLayer{
		Address: valuePtr("localhost:8080"), Restore: valuePtr(false),
		StoreInterval: valuePtr(duration(300 * time.Second)), StoreFile: valuePtr(""),
		DatabaseDSN: valuePtr(""), Key: valuePtr(""), CryptoKey: valuePtr(""),
		AuditFile: valuePtr(""), AuditURL: valuePtr(""),
	}
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(output)
	var cli Server
	flags.StringVar(&cli.Address, "a", *defaults.Address, "HTTP server address")
	interval := flags.Int("i", 300, "Store interval in seconds. 0 means synchronous write after every update")
	flags.StringVar(&cli.StoreFile, "f", "", "File storage path")
	flags.BoolVar(&cli.Restore, "r", false, "Restore saved metrics from file on start")
	flags.StringVar(&cli.DatabaseDSN, "d", "", "PostgreSQL database connection string")
	flags.StringVar(&cli.Key, "k", "", "Key for signing request and response bodies")
	flags.StringVar(&cli.CryptoKey, "crypto-key", "", "Path to the RSA private key PEM file for request decryption")
	flags.StringVar(&cli.AuditFile, "audit-file", "", "Path to the audit log file (disabled when empty)")
	flags.StringVar(&cli.AuditURL, "audit-url", "", "Audit receiver HTTP URL (disabled when empty)")
	path := configPath(flags)
	if err := flags.Parse(args); err != nil {
		return Server{}, err
	}
	if flags.NArg() != 0 {
		return Server{}, fmt.Errorf("unexpected positional arguments: %q", flags.Args())
	}
	var file serverLayer
	if err := loadJSON(selectedPath(*path, getenv), &file); err != nil {
		return Server{}, err
	}
	if file.StoreInterval != nil && *file.StoreInterval < 0 {
		return Server{}, fmt.Errorf("store_interval must be nonnegative")
	}
	var flagLayer, envLayer serverLayer
	changed := visited(flags)
	if changed["a"] {
		flagLayer.Address = &cli.Address
	}
	if changed["r"] {
		flagLayer.Restore = &cli.Restore
	}
	if changed["f"] {
		flagLayer.StoreFile = &cli.StoreFile
	}
	if changed["d"] {
		flagLayer.DatabaseDSN = &cli.DatabaseDSN
	}
	if changed["k"] {
		flagLayer.Key = &cli.Key
	}
	if changed["crypto-key"] {
		flagLayer.CryptoKey = &cli.CryptoKey
	}
	if changed["audit-file"] {
		flagLayer.AuditFile = &cli.AuditFile
	}
	if changed["audit-url"] {
		flagLayer.AuditURL = &cli.AuditURL
	}
	if changed["i"] {
		value, err := seconds(*interval)
		if err != nil {
			return Server{}, fmt.Errorf("invalid -i: %w", err)
		}
		if value < 0 {
			return Server{}, fmt.Errorf("-i must be nonnegative")
		}
		flagLayer.StoreInterval = valuePtr(duration(value))
	}
	for _, option := range []struct {
		name   string
		target **string
	}{
		{"ADDRESS", &envLayer.Address},
		{"FILE_STORAGE_PATH", &envLayer.StoreFile},
		{"STORE_FILE", &envLayer.StoreFile},
		{"DATABASE_DSN", &envLayer.DatabaseDSN},
		{"KEY", &envLayer.Key},
		{"CRYPTO_KEY", &envLayer.CryptoKey},
		{"AUDIT_FILE", &envLayer.AuditFile},
		{"AUDIT_URL", &envLayer.AuditURL},
	} {
		if value := getenv(option.name); value != "" {
			*option.target = &value
		}
	}
	if raw := getenv("STORE_INTERVAL"); raw != "" {
		number, err := strconv.Atoi(raw)
		if err != nil {
			return Server{}, fmt.Errorf("invalid STORE_INTERVAL %q: %w", raw, err)
		}
		value, err := seconds(number)
		if err != nil {
			return Server{}, fmt.Errorf("invalid STORE_INTERVAL %q: %w", raw, err)
		}
		if value < 0 {
			return Server{}, fmt.Errorf("STORE_INTERVAL must be nonnegative")
		}
		envLayer.StoreInterval = valuePtr(duration(value))
	}
	if raw := getenv("RESTORE"); raw != "" {
		value, err := strconv.ParseBool(raw)
		if err != nil {
			return Server{}, fmt.Errorf("invalid RESTORE %q: %w", raw, err)
		}
		envLayer.Restore = &value
	}
	merged, err := mergeSettings(defaults, file, flagLayer, envLayer)
	if err != nil {
		return Server{}, err
	}
	return Server{
		Address: *merged.Address, Restore: *merged.Restore,
		StoreInterval: time.Duration(*merged.StoreInterval), StoreFile: *merged.StoreFile,
		DatabaseDSN: *merged.DatabaseDSN, Key: *merged.Key, CryptoKey: *merged.CryptoKey,
		AuditFile: *merged.AuditFile, AuditURL: *merged.AuditURL,
	}, nil
}
