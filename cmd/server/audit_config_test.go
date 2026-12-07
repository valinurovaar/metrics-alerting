package main

import (
	"flag"
	"testing"
)

func TestAuditConfig(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		envFile string
		envURL  string
		want    auditConfig
	}{
		{name: "disabled by default"},
		{
			name: "file only",
			args: []string{"--audit-file", "audit.jsonl"},
			want: auditConfig{File: "audit.jsonl"},
		},
		{
			name: "URL only",
			args: []string{"--audit-url", "http://localhost:8081/audit"},
			want: auditConfig{URL: "http://localhost:8081/audit"},
		},
		{
			name: "both flags",
			args: []string{"--audit-file=flag.jsonl", "--audit-url=https://example.com/flags"},
			want: auditConfig{File: "flag.jsonl", URL: "https://example.com/flags"},
		},
		{
			name:    "environment only",
			envFile: "env.jsonl",
			envURL:  "https://example.com/env",
			want:    auditConfig{File: "env.jsonl", URL: "https://example.com/env"},
		},
		{
			name:    "environment overrides flags",
			args:    []string{"--audit-file=flag.jsonl", "--audit-url=https://example.com/flags"},
			envFile: "env.jsonl",
			envURL:  "https://example.com/env",
			want:    auditConfig{File: "env.jsonl", URL: "https://example.com/env"},
		},
		{
			name:    "independent receivers",
			args:    []string{"--audit-url=https://example.com/flags"},
			envFile: "env.jsonl",
			want:    auditConfig{File: "env.jsonl", URL: "https://example.com/flags"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Setenv("AUDIT_FILE", tt.envFile)
			t.Setenv("AUDIT_URL", tt.envURL)
			var cfg auditConfig
			flags := flag.NewFlagSet("server", flag.ContinueOnError)
			cfg.registerFlags(flags)
			if err := flags.Parse(tt.args); err != nil {
				t.Fatal(err)
			}
			cfg.applyEnv()
			if cfg != tt.want {
				t.Fatalf("audit config = %+v, want %+v", cfg, tt.want)
			}
		})
	}
}
