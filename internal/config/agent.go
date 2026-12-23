package config

import (
	"flag"
	"fmt"
	"io"
	"strconv"
	"time"
)

// Agent contains the resolved settings for collecting and reporting metrics.
type Agent struct {
	Address        string
	ReportInterval time.Duration
	PollInterval   time.Duration
	Key            string
	CryptoKey      string
	RateLimit      int
}

// agentLayer uses pointers to distinguish absent settings from zero values.
type agentLayer struct {
	Address        *string   `json:"address"`
	ReportInterval *duration `json:"report_interval"`
	PollInterval   *duration `json:"poll_interval"`
	Key            *string   `json:"key"`
	CryptoKey      *string   `json:"crypto_key"`
	RateLimit      *int      `json:"rate_limit"`
}

// ParseAgent resolves settings from defaults, JSON, explicit flags and the
// environment, in increasing order of priority. Intervals in flags and the
// environment are integer seconds. JSON intervals use Go duration strings.
func ParseAgent(args []string, getenv func(string) string, output io.Writer) (Agent, error) {
	if getenv == nil {
		getenv = func(string) string { return "" }
	}
	if output == nil {
		output = io.Discard
	}
	defaults := agentLayer{
		Address: valuePtr("localhost:8080"), ReportInterval: valuePtr(duration(10 * time.Second)),
		PollInterval: valuePtr(duration(2 * time.Second)), Key: valuePtr(""),
		CryptoKey: valuePtr(""), RateLimit: valuePtr(3),
	}
	flags := flag.NewFlagSet("agent", flag.ContinueOnError)
	flags.SetOutput(output)
	var cli Agent
	flags.StringVar(&cli.Address, "a", *defaults.Address, "HTTP server address")
	report := flags.Int("r", 10, "Report interval in seconds")
	poll := flags.Int("p", 2, "Poll interval in seconds")
	flags.StringVar(&cli.Key, "k", "", "Key for signing request bodies")
	flags.StringVar(&cli.CryptoKey, "crypto-key", "", "Path to the RSA public key PEM file for request encryption")
	flags.IntVar(&cli.RateLimit, "l", 3, "Maximum number of concurrent outgoing requests")
	path := configPath(flags)
	if err := flags.Parse(args); err != nil {
		return Agent{}, err
	}
	if flags.NArg() != 0 {
		return Agent{}, fmt.Errorf("agent does not accept positional arguments")
	}
	var file agentLayer
	if err := loadJSON(selectedPath(*path, getenv), &file); err != nil {
		return Agent{}, fmt.Errorf("load agent config: %w", err)
	}
	if file.ReportInterval != nil && *file.ReportInterval <= 0 {
		return Agent{}, fmt.Errorf("report_interval must be positive")
	}
	if file.PollInterval != nil && *file.PollInterval <= 0 {
		return Agent{}, fmt.Errorf("poll_interval must be positive")
	}
	if file.RateLimit != nil && *file.RateLimit <= 0 {
		return Agent{}, fmt.Errorf("rate_limit must be positive")
	}
	var flagLayer, envLayer agentLayer
	changed := visited(flags)
	if changed["a"] {
		flagLayer.Address = &cli.Address
	}
	if changed["k"] {
		flagLayer.Key = &cli.Key
	}
	if changed["crypto-key"] {
		flagLayer.CryptoKey = &cli.CryptoKey
	}
	if changed["l"] {
		if cli.RateLimit <= 0 {
			return Agent{}, fmt.Errorf("-l must be positive")
		}
		flagLayer.RateLimit = &cli.RateLimit
	}
	for _, option := range []struct {
		flag    string
		seconds int
		target  **duration
	}{
		{"r", *report, &flagLayer.ReportInterval},
		{"p", *poll, &flagLayer.PollInterval},
	} {
		if changed[option.flag] {
			value, err := positiveDuration(option.seconds)
			if err != nil {
				return Agent{}, fmt.Errorf("invalid -%s: %w", option.flag, err)
			}
			*option.target = valuePtr(value)
		}
	}
	if value := getenv("ADDRESS"); value != "" {
		envLayer.Address = &value
	}
	if value := getenv("KEY"); value != "" {
		envLayer.Key = &value
	}
	if value := getenv("CRYPTO_KEY"); value != "" {
		envLayer.CryptoKey = &value
	}
	for _, option := range []struct {
		name   string
		target **duration
	}{
		{"REPORT_INTERVAL", &envLayer.ReportInterval},
		{"POLL_INTERVAL", &envLayer.PollInterval},
	} {
		if raw := getenv(option.name); raw != "" {
			number, err := strconv.Atoi(raw)
			if err != nil {
				return Agent{}, fmt.Errorf("invalid %s %q: %w", option.name, raw, err)
			}
			value, err := positiveDuration(number)
			if err != nil {
				return Agent{}, fmt.Errorf("invalid %s %q: %w", option.name, raw, err)
			}
			*option.target = valuePtr(value)
		}
	}
	if raw := getenv("RATE_LIMIT"); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			return Agent{}, fmt.Errorf("RATE_LIMIT must be a positive integer, got %q", raw)
		}
		envLayer.RateLimit = &value
	}
	merged, err := mergeSettings(defaults, file, flagLayer, envLayer)
	if err != nil {
		return Agent{}, err
	}
	return Agent{
		Address: *merged.Address, ReportInterval: time.Duration(*merged.ReportInterval),
		PollInterval: time.Duration(*merged.PollInterval), Key: *merged.Key,
		CryptoKey: *merged.CryptoKey, RateLimit: *merged.RateLimit,
	}, nil
}
