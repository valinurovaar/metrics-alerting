package config

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"
)

// Agent contains the resolved settings for collecting and reporting metrics.
// Intervals are durations so JSON can express periods shorter than one second.
type Agent struct {
	Address        string
	ReportInterval time.Duration
	PollInterval   time.Duration
	Key            string
	CryptoKey      string
	RateLimit      int
}

type agentFile struct {
	Address        string   `json:"address"`
	ReportInterval Duration `json:"report_interval"`
	PollInterval   Duration `json:"poll_interval"`
	Key            string   `json:"key"`
	CryptoKey      string   `json:"crypto_key"`
	RateLimit      int      `json:"rate_limit"`
}

// ParseAgent resolves settings in order of increasing priority: defaults, JSON
// file, explicitly supplied command-line flags, and nonempty environment values.
// The JSON file is selected by CONFIG or the -c/-config aliases. Flag and
// environment intervals retain their integer-seconds format; JSON uses duration
// strings. Invalid numeric environment values emit a warning to output and keep
// the lower-priority value. Flag errors and invalid files return an error.
// A nil getenv ignores environment values; a nil output discards diagnostics.
func ParseAgent(args []string, getenv func(string) string, output io.Writer) (Agent, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if output == nil {
		output = io.Discard
	}
	cfg := Agent{
		Address:        "localhost:8080",
		ReportInterval: 10 * time.Second,
		PollInterval:   2 * time.Second,
		RateLimit:      3,
	}
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	flags.SetOutput(output)
	flagValues := cfg
	flags.StringVar(&flagValues.Address, "a", cfg.Address, "HTTP server address")
	reportSeconds := flags.Int("r", 10, "Report interval in seconds")
	pollSeconds := flags.Int("p", 2, "Poll interval in seconds")
	flags.StringVar(&flagValues.Key, "k", cfg.Key, "Key for signing request bodies")
	flags.StringVar(&flagValues.CryptoKey, "crypto-key", cfg.CryptoKey, "Path to the RSA public key PEM file for request encryption")
	flags.IntVar(&flagValues.RateLimit, "l", cfg.RateLimit, "Maximum number of concurrent outgoing requests")
	path := ConfigPath(flags)
	if err := flags.Parse(args); err != nil {
		return Agent{}, err
	}
	if flags.NArg() != 0 {
		return Agent{}, fmt.Errorf("agent does not accept positional arguments")
	}
	if filename := SelectedPath(*path, getenv); filename != "" {
		file := agentFile{
			Address:        cfg.Address,
			ReportInterval: Duration(cfg.ReportInterval),
			PollInterval:   Duration(cfg.PollInterval),
			Key:            cfg.Key,
			CryptoKey:      cfg.CryptoKey,
			RateLimit:      cfg.RateLimit,
		}
		if err := LoadJSON(filename, &file); err != nil {
			return Agent{}, fmt.Errorf("load agent config: %w", err)
		}
		if file.ReportInterval <= 0 {
			return Agent{}, fmt.Errorf("report_interval must be positive")
		}
		if file.PollInterval <= 0 {
			return Agent{}, fmt.Errorf("poll_interval must be positive")
		}
		if file.RateLimit <= 0 {
			return Agent{}, fmt.Errorf("rate_limit must be positive")
		}
		cfg = Agent{
			Address:        file.Address,
			ReportInterval: time.Duration(file.ReportInterval),
			PollInterval:   time.Duration(file.PollInterval),
			Key:            file.Key,
			CryptoKey:      file.CryptoKey,
			RateLimit:      file.RateLimit,
		}
	}
	explicit := Visited(flags)
	if explicit["a"] {
		cfg.Address = flagValues.Address
	}
	if explicit["r"] {
		value, err := Seconds(*reportSeconds)
		if err != nil {
			return Agent{}, fmt.Errorf("invalid -r: %w", err)
		}
		cfg.ReportInterval = value
	}
	if explicit["p"] {
		value, err := Seconds(*pollSeconds)
		if err != nil {
			return Agent{}, fmt.Errorf("invalid -p: %w", err)
		}
		cfg.PollInterval = value
	}
	if explicit["k"] {
		cfg.Key = flagValues.Key
	}
	if explicit["crypto-key"] {
		cfg.CryptoKey = flagValues.CryptoKey
	}
	if explicit["l"] {
		cfg.RateLimit = flagValues.RateLimit
	}
	if value := getenv("ADDRESS"); value != "" {
		cfg.Address = value
	}
	for _, option := range []struct {
		name  string
		value *time.Duration
	}{
		{name: "REPORT_INTERVAL", value: &cfg.ReportInterval},
		{name: "POLL_INTERVAL", value: &cfg.PollInterval},
	} {
		if value := getenv(option.name); value != "" {
			seconds, err := strconv.Atoi(value)
			if err == nil {
				var duration time.Duration
				duration, err = Seconds(seconds)
				if err == nil {
					*option.value = duration
				}
			}
			if err != nil {
				fmt.Fprintf(output, "Warning: invalid %s %q, using current value %s\n", option.name, value, *option.value)
			}
		}
	}
	if value := getenv("KEY"); value != "" {
		cfg.Key = value
	}
	if value := getenv("CRYPTO_KEY"); value != "" {
		cfg.CryptoKey = value
	}
	if value := getenv("RATE_LIMIT"); value != "" {
		if limit, err := strconv.Atoi(value); err == nil && limit > 0 {
			cfg.RateLimit = limit
		} else {
			fmt.Fprintf(output, "Warning: invalid RATE_LIMIT %q, using current value %d\n", value, cfg.RateLimit)
		}
	}
	return cfg, nil
}
