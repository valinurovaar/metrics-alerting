package config

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"
)

// Server contains the effective server settings after merging the defaults,
// JSON file, explicitly supplied flags, and nonempty environment variables.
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

type serverFile struct {
	Address       string   `json:"address"`
	Restore       bool     `json:"restore"`
	StoreInterval Duration `json:"store_interval"`
	StoreFile     string   `json:"store_file"`
	DatabaseDSN   string   `json:"database_dsn"`
	Key           string   `json:"key"`
	CryptoKey     string   `json:"crypto_key"`
	AuditFile     string   `json:"audit_file"`
	AuditURL      string   `json:"audit_url"`
}

// ParseServer parses all server options. The precedence is defaults, JSON,
// explicit flags, then nonempty environment variables. JSON durations use Go
// duration strings; the -i flag and STORE_INTERVAL keep their integer-seconds
// format. CONFIG selects the file ahead of -c/-config. STORE_FILE overrides the
// legacy FILE_STORAGE_PATH variable when both are nonempty.
//
// Invalid files and flag values return an error. Invalid STORE_INTERVAL or
// RESTORE environment values leave the lower-priority setting in place and
// produce a warning in output. -h returns flag.ErrHelp without reading a file.
// A nil getenv ignores environment variables; a nil output discards diagnostics.
func ParseServer(args []string, getenv func(string) string, output io.Writer) (Server, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if output == nil {
		output = io.Discard
	}
	flags := flag.NewFlagSet("server", flag.ContinueOnError)
	flags.SetOutput(output)
	var cli Server
	flags.StringVar(&cli.Address, "a", "localhost:8080", "HTTP server address")
	intervalSeconds := flags.Int("i", 300, "Store interval in seconds. 0 means synchronous write after every update")
	flags.StringVar(&cli.StoreFile, "f", "", "File storage path")
	flags.BoolVar(&cli.Restore, "r", false, "Restore saved metrics from file on start")
	flags.StringVar(&cli.DatabaseDSN, "d", "", "PostgreSQL database connection string")
	flags.StringVar(&cli.Key, "k", "", "Key for signing request and response bodies")
	flags.StringVar(&cli.CryptoKey, "crypto-key", "", "Path to the RSA private key PEM file for request decryption")
	flags.StringVar(&cli.AuditFile, "audit-file", "", "Path to the audit log file (disabled when empty)")
	flags.StringVar(&cli.AuditURL, "audit-url", "", "Audit receiver HTTP URL (disabled when empty)")
	path := ConfigPath(flags)
	if err := flags.Parse(args); err != nil {
		return Server{}, err
	}
	if flags.NArg() != 0 {
		return Server{}, fmt.Errorf("unexpected positional arguments: %q", flags.Args())
	}

	file := serverFile{Address: "localhost:8080", StoreInterval: Duration(300 * time.Second)}
	if filename := SelectedPath(*path, getenv); filename != "" {
		if err := LoadJSON(filename, &file); err != nil {
			return Server{}, err
		}
		if file.StoreInterval < 0 {
			return Server{}, fmt.Errorf("store_interval must be nonnegative")
		}
	}
	cfg := Server{
		Address: file.Address, Restore: file.Restore,
		StoreInterval: time.Duration(file.StoreInterval), StoreFile: file.StoreFile,
		DatabaseDSN: file.DatabaseDSN, Key: file.Key, CryptoKey: file.CryptoKey,
		AuditFile: file.AuditFile, AuditURL: file.AuditURL,
	}
	changed := Visited(flags)
	for _, option := range []struct {
		name   string
		value  string
		target *string
	}{
		{"a", cli.Address, &cfg.Address},
		{"f", cli.StoreFile, &cfg.StoreFile},
		{"d", cli.DatabaseDSN, &cfg.DatabaseDSN},
		{"k", cli.Key, &cfg.Key},
		{"crypto-key", cli.CryptoKey, &cfg.CryptoKey},
		{"audit-file", cli.AuditFile, &cfg.AuditFile},
		{"audit-url", cli.AuditURL, &cfg.AuditURL},
	} {
		if changed[option.name] {
			*option.target = option.value
		}
	}
	if changed["r"] {
		cfg.Restore = cli.Restore
	}
	if changed["i"] {
		interval, err := Seconds(*intervalSeconds)
		if err != nil {
			return Server{}, fmt.Errorf("invalid -i: %w", err)
		}
		cfg.StoreInterval = interval
	}

	for _, option := range []struct {
		name   string
		target *string
	}{
		{"ADDRESS", &cfg.Address},
		{"FILE_STORAGE_PATH", &cfg.StoreFile},
		{"STORE_FILE", &cfg.StoreFile},
		{"DATABASE_DSN", &cfg.DatabaseDSN},
		{"KEY", &cfg.Key},
		{"CRYPTO_KEY", &cfg.CryptoKey},
		{"AUDIT_FILE", &cfg.AuditFile},
		{"AUDIT_URL", &cfg.AuditURL},
	} {
		if value := getenv(option.name); value != "" {
			*option.target = value
		}
	}
	if value := getenv("STORE_INTERVAL"); value != "" {
		seconds, err := strconv.Atoi(value)
		var interval time.Duration
		if err == nil {
			interval, err = Seconds(seconds)
		}
		if err != nil {
			fmt.Fprintf(output, "invalid STORE_INTERVAL %q, using current value %s\n", value, cfg.StoreInterval)
		} else {
			cfg.StoreInterval = interval
		}
	}
	if value := getenv("RESTORE"); value != "" {
		restore, err := strconv.ParseBool(value)
		if err != nil {
			fmt.Fprintf(output, "invalid RESTORE %q, using current value %t\n", value, cfg.Restore)
		} else {
			cfg.Restore = restore
		}
	}
	return cfg, nil
}
