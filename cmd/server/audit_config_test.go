package main

import (
	"io"
	"testing"

	"metrics-alerting/internal/config"
)

func TestAuditConfig(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		envFile  string
		envURL   string
		wantFile string
		wantURL  string
	}{
		{name: "disabled by default"},
		{
			name:     "file only",
			args:     []string{"--audit-file", "audit.jsonl"},
			wantFile: "audit.jsonl",
		},
		{
			name:    "URL only",
			args:    []string{"--audit-url", "http://localhost:8081/audit"},
			wantURL: "http://localhost:8081/audit",
		},
		{
			name:     "both flags",
			args:     []string{"--audit-file=flag.jsonl", "--audit-url=https://example.com/flags"},
			wantFile: "flag.jsonl", wantURL: "https://example.com/flags",
		},
		{
			name:     "environment only",
			envFile:  "env.jsonl",
			envURL:   "https://example.com/env",
			wantFile: "env.jsonl", wantURL: "https://example.com/env",
		},
		{
			name:     "environment overrides flags",
			args:     []string{"--audit-file=flag.jsonl", "--audit-url=https://example.com/flags"},
			envFile:  "env.jsonl",
			envURL:   "https://example.com/env",
			wantFile: "env.jsonl", wantURL: "https://example.com/env",
		},
		{
			name:     "independent receivers",
			args:     []string{"--audit-url=https://example.com/flags"},
			envFile:  "env.jsonl",
			wantFile: "env.jsonl", wantURL: "https://example.com/flags",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := map[string]string{"AUDIT_FILE": tt.envFile, "AUDIT_URL": tt.envURL}
			cfg, err := config.ParseServer(tt.args, func(name string) string { return env[name] }, io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.AuditFile != tt.wantFile || cfg.AuditURL != tt.wantURL {
				t.Fatalf("audit file/URL = %q/%q, want %q/%q", cfg.AuditFile, cfg.AuditURL, tt.wantFile, tt.wantURL)
			}
		})
	}
}
