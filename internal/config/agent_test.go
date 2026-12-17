package config

import (
	"bytes"
	"errors"
	"flag"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeAgentConfig(t *testing.T, data string) string {
	t.Helper()
	filename := filepath.Join(t.TempDir(), "agent.json")
	if err := os.WriteFile(filename, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	return filename
}

func agentTestDefaults() Agent {
	return Agent{Address: "localhost:8080", ReportInterval: 10 * time.Second, PollInterval: 2 * time.Second, RateLimit: 3}
}

func TestParseAgentLayers(t *testing.T) {
	for _, test := range []struct {
		name     string
		file     string
		args     []string
		env      map[string]string
		want     Agent
		warnings []string
	}{
		{name: "defaults", want: agentTestDefaults()},
		{
			name: "all JSON options",
			file: `{"address":"file:9000","report_interval":"1500ms","poll_interval":"250ms","key":"file-secret","crypto_key":"file-public.pem","rate_limit":5}`,
			want: Agent{Address: "file:9000", ReportInterval: 1500 * time.Millisecond, PollInterval: 250 * time.Millisecond, Key: "file-secret", CryptoKey: "file-public.pem", RateLimit: 5},
		},
		{
			name: "partial JSON preserves defaults",
			file: `{"crypto_key":"public.pem"}`,
			want: Agent{Address: "localhost:8080", ReportInterval: 10 * time.Second, PollInterval: 2 * time.Second, CryptoKey: "public.pem", RateLimit: 3},
		},
		{
			name: "empty JSON preserves defaults",
			file: `{}`,
			want: agentTestDefaults(),
		},
		{
			name: "flags override file independently",
			file: `{"address":"file:9000","report_interval":"1500ms","poll_interval":"250ms","key":"file-secret","crypto_key":"file-public.pem","rate_limit":5}`,
			args: []string{"-a", "flag:9001", "-r", "9", "-k", "flag-secret"},
			want: Agent{Address: "flag:9001", ReportInterval: 9 * time.Second, PollInterval: 250 * time.Millisecond, Key: "flag-secret", CryptoKey: "file-public.pem", RateLimit: 5},
		},
		{
			name: "explicit default values and empty strings override file",
			file: `{"address":"file:9000","report_interval":"1500ms","poll_interval":"250ms","key":"file-secret","crypto_key":"file-public.pem","rate_limit":5}`,
			args: []string{"-a=", "-r=10", "-p=2", "-k=", "-crypto-key=", "-l=3"},
			want: Agent{ReportInterval: 10 * time.Second, PollInterval: 2 * time.Second, RateLimit: 3},
		},
		{
			name: "environment overrides all other layers",
			file: `{"address":"file:9000","report_interval":"1500ms","poll_interval":"250ms","key":"file-secret","crypto_key":"file-public.pem","rate_limit":5}`,
			args: []string{"-a=flag:9001", "-r=9", "-p=8", "-k=flag-secret", "-crypto-key=flag.pem", "-l=7"},
			env: map[string]string{
				"ADDRESS": "env:9002", "REPORT_INTERVAL": "11", "POLL_INTERVAL": "12", "KEY": "env-secret", "CRYPTO_KEY": "env-public.pem", "RATE_LIMIT": "13",
			},
			want: Agent{Address: "env:9002", ReportInterval: 11 * time.Second, PollInterval: 12 * time.Second, Key: "env-secret", CryptoKey: "env-public.pem", RateLimit: 13},
		},
		{
			name: "empty environment keeps lower values",
			file: `{"address":"file:9000","report_interval":"1500ms","poll_interval":"250ms","key":"file-secret","crypto_key":"file-public.pem","rate_limit":5}`,
			args: []string{"-a=flag:9001"},
			env:  map[string]string{"ADDRESS": "", "REPORT_INTERVAL": "", "POLL_INTERVAL": "", "KEY": "", "CRYPTO_KEY": "", "RATE_LIMIT": ""},
			want: Agent{Address: "flag:9001", ReportInterval: 1500 * time.Millisecond, PollInterval: 250 * time.Millisecond, Key: "file-secret", CryptoKey: "file-public.pem", RateLimit: 5},
		},
		{
			name:     "invalid numeric environment warns and keeps lower values",
			file:     `{"report_interval":"1500ms","poll_interval":"250ms","rate_limit":5}`,
			args:     []string{"-p=8"},
			env:      map[string]string{"REPORT_INTERVAL": "1s", "POLL_INTERVAL": "1.5", "RATE_LIMIT": "0"},
			want:     Agent{Address: "localhost:8080", ReportInterval: 1500 * time.Millisecond, PollInterval: 8 * time.Second, RateLimit: 5},
			warnings: []string{"invalid REPORT_INTERVAL", "invalid POLL_INTERVAL", "invalid RATE_LIMIT"},
		},
		{
			name:     "overflow environment warns and keeps lower values",
			env:      map[string]string{"REPORT_INTERVAL": "9223372036854775807", "POLL_INTERVAL": "99999999999999999999999", "RATE_LIMIT": "-1"},
			want:     agentTestDefaults(),
			warnings: []string{"invalid REPORT_INTERVAL", "invalid POLL_INTERVAL", "invalid RATE_LIMIT"},
		},
		{
			name: "nonpositive legacy flags retain setter fallback semantics",
			args: []string{"-r=0", "-p=-1", "-l=0"},
			want: Agent{Address: "localhost:8080", PollInterval: -time.Second},
		},
		{
			name: "nonpositive legacy environment intervals retain setter fallback semantics",
			env:  map[string]string{"REPORT_INTERVAL": "0", "POLL_INTERVAL": "-1"},
			want: Agent{Address: "localhost:8080", PollInterval: -time.Second, RateLimit: 3},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			args := append([]string(nil), test.args...)
			if test.file != "" {
				args = append([]string{"-c", writeAgentConfig(t, test.file)}, args...)
			}
			var diagnostics bytes.Buffer
			cfg, err := ParseAgent(args, func(key string) string { return test.env[key] }, &diagnostics)
			if err != nil {
				t.Fatal(err)
			}
			if cfg != test.want {
				t.Fatalf("config = %+v, want %+v", cfg, test.want)
			}
			for _, warning := range test.warnings {
				if !strings.Contains(diagnostics.String(), warning) {
					t.Errorf("missing warning %q in %q", warning, diagnostics.String())
				}
			}
			if len(test.warnings) == 0 && diagnostics.Len() != 0 {
				t.Errorf("unexpected diagnostics: %q", diagnostics.String())
			}
		})
	}
}

func TestParseAgentConfigSelection(t *testing.T) {
	first := writeAgentConfig(t, `{"address":"first:9000"}`)
	second := writeAgentConfig(t, `{"address":"second:9001"}`)
	missing := filepath.Join(t.TempDir(), "does-not-exist.json")
	for _, test := range []struct {
		name string
		args []string
		env  string
		want string
	}{
		{name: "short alias", args: []string{"-c", first}, want: "first:9000"},
		{name: "long alias", args: []string{"-config=" + second}, want: "second:9001"},
		{name: "last alias wins", args: []string{"-config", first, "-c", second}, want: "second:9001"},
		{name: "reverse alias order", args: []string{"-c", second, "-config", first}, want: "first:9000"},
		{name: "CONFIG only", env: first, want: "first:9000"},
		{name: "CONFIG overrides flag", args: []string{"-c", missing}, env: second, want: "second:9001"},
		{name: "empty CONFIG keeps flag", args: []string{"-c", first}, want: "first:9000"},
		{name: "empty flag disables file", args: []string{"-c", first, "-config="}, want: "localhost:8080"},
	} {
		t.Run(test.name, func(t *testing.T) {
			cfg, err := ParseAgent(test.args, func(key string) string {
				if key == "CONFIG" {
					return test.env
				}
				return ""
			}, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Address != test.want {
				t.Errorf("address = %q, want %q", cfg.Address, test.want)
			}
		})
	}
}

func TestParseAgentRejectsInvalidFiles(t *testing.T) {
	for name, data := range map[string]string{
		"zero report period":          `{"report_interval":"0s"}`,
		"negative report period":      `{"report_interval":"-1s"}`,
		"zero poll period":            `{"poll_interval":"0s"}`,
		"negative poll period":        `{"poll_interval":"-1ms"}`,
		"zero rate limit":             `{"rate_limit":0}`,
		"negative rate limit":         `{"rate_limit":-1}`,
		"integer duration":            `{"report_interval":1}`,
		"duration missing units":      `{"poll_interval":"1"}`,
		"duration overflow":           `{"poll_interval":"999999999999999999999s"}`,
		"malformed JSON":              `{"address":`,
		"unknown option":              `{"adress":"typo"}`,
		"wrong option type":           `{"rate_limit":"3"}`,
		"null field":                  `{"crypto_key":null}`,
		"wrong top level":             `[{}]`,
		"trailing object":             `{} {}`,
		"JSON does not allow comment": "{\n// comment\n}",
	} {
		t.Run(name, func(t *testing.T) {
			// An invalid file is rejected even when the bad field has a flag override.
			_, err := ParseAgent([]string{"-c", writeAgentConfig(t, data), "-r=10", "-p=2", "-l=3"}, nil, nil)
			if err == nil {
				t.Fatal("invalid JSON configuration was accepted")
			}
		})
	}
	_, err := ParseAgent([]string{"-c", filepath.Join(t.TempDir(), "missing.json")}, nil, nil)
	if err == nil {
		t.Fatal("missing configuration file was ignored")
	}
}

func TestParseAgentFlagsAndHelp(t *testing.T) {
	for _, args := range [][]string{
		{"-unknown"}, {"-r=1s"}, {"-p=abc"}, {"-l=many"}, {"-c"}, {"-r=9223372036854775807"}, {"-p=-9223372036854775808"}, {"extra"},
	} {
		if _, err := ParseAgent(args, nil, nil); err == nil {
			t.Errorf("invalid arguments %q were accepted", args)
		}
	}
	var output bytes.Buffer
	_, err := ParseAgent([]string{"-h"}, func(key string) string {
		if key == "CONFIG" {
			return "missing-config.json"
		}
		return ""
	}, &output)
	if !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("-h error = %v, want flag.ErrHelp", err)
	}
	for _, option := range []string{"-a", "-r", "-p", "-l", "-k", "-crypto-key", "-c", "-config"} {
		if !strings.Contains(output.String(), option) {
			t.Errorf("help does not list %s: %s", option, output.String())
		}
	}
	cfg, err := ParseAgent(nil, nil, nil)
	if err != nil || cfg != agentTestDefaults() {
		t.Fatalf("default config with nil optional functions = %+v, %v", cfg, err)
	}
}
