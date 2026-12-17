// Package config parses agent and server settings without modifying global
// flags or the process environment. In increasing order of precedence, settings
// come from defaults, a JSON file, command-line flags, and environment variables.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"math"
	"os"
	"time"

	"dario.cat/mergo"
)

// valuePtr marks a value as present, including its zero value.
func valuePtr[T any](value T) *T { return &value }

// mergeSettings overlays only present fields from each layer in order.
func mergeSettings[T any](base T, layers ...T) (T, error) {
	for _, layer := range layers {
		if err := mergo.Merge(&base, layer, mergo.WithOverride, mergo.WithoutDereference); err != nil {
			return base, fmt.Errorf("merge configuration: %w", err)
		}
	}
	return base, nil
}

// duration is a time.Duration encoded in JSON as a string such as "1s" or
// "500ms". The application parser validates the allowed range of each interval.
type duration time.Duration

// UnmarshalJSON reads a duration string without rounding to whole seconds.
// Numbers, null, and strings that time.ParseDuration cannot parse are rejected.
func (d *duration) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 || data[0] != '"' {
		return errors.New("duration must be a JSON string such as \"1s\"")
	}
	var text string
	if err := json.Unmarshal(data, &text); err != nil {
		return fmt.Errorf("decode duration string: %w", err)
	}
	value, err := time.ParseDuration(text)
	if err != nil {
		return fmt.Errorf("parse duration: %w", err)
	}
	*d = duration(value)
	return nil
}

// loadJSON reads exactly one JSON object into destination. Unknown fields and
// null option values are rejected to surface configuration mistakes at startup.
// An empty filename leaves destination unchanged. Relative filenames are
// resolved against the process working directory, as are paths in the file.
func loadJSON(filename string, destination any) error {
	if filename == "" {
		return nil
	}
	data, err := os.ReadFile(filename)
	if err != nil {
		return fmt.Errorf("read configuration %q: %w", filename, err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return fmt.Errorf("decode configuration %q: %w", filename, err)
	}
	if fields == nil {
		return fmt.Errorf("configuration %q must be a JSON object", filename)
	}
	for name, value := range fields {
		if bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("configuration %q: option %q cannot be null", filename, name)
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(destination); err != nil {
		return fmt.Errorf("decode configuration %q: %w", filename, err)
	}
	return nil
}

// configPath registers -c and -config as aliases of the same optional filename.
// If both are passed, the last occurrence wins.
func configPath(flags *flag.FlagSet) *string {
	var filename string
	flags.StringVar(&filename, "c", "", "Path to the JSON configuration file")
	flags.StringVar(&filename, "config", "", "Path to the JSON configuration file (alias of -c)")
	return &filename
}

// selectedPath lets a nonempty CONFIG environment variable override the
// command-line filename. Empty environment values leave the filename unchanged.
func selectedPath(filename string, getenv func(string) string) string {
	if value := getenv("CONFIG"); value != "" {
		return value
	}
	return filename
}

// visited returns the names of explicitly supplied flags, including flags whose
// supplied values equal their defaults. This preserves false, zero, and empty
// string overrides of values read from JSON.
func visited(flags *flag.FlagSet) map[string]bool {
	visited := make(map[string]bool)
	flags.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	return visited
}

// seconds converts legacy integer-second CLI and environment values without
// overflowing the nanosecond representation of time.Duration.
func seconds(value int) (time.Duration, error) {
	seconds := int64(value)
	if seconds > math.MaxInt64/int64(time.Second) || seconds < math.MinInt64/int64(time.Second) {
		return 0, errors.New("interval in seconds overflows time.Duration")
	}
	return time.Duration(seconds) * time.Second, nil
}

func positiveDuration(value int) (duration, error) {
	interval, err := seconds(value)
	if err != nil {
		return 0, err
	}
	if interval <= 0 {
		return 0, errors.New("interval must be positive")
	}
	return duration(interval), nil
}
