package main

import (
	"flag"
	"os"
)

type auditConfig struct {
	File string
	URL  string
}

func (c *auditConfig) registerFlags(flags *flag.FlagSet) {
	flags.StringVar(&c.File, "audit-file", "", "Path to the audit log file (disabled when empty)")
	flags.StringVar(&c.URL, "audit-url", "", "Audit receiver HTTP URL (disabled when empty)")
}

func (c *auditConfig) applyEnv() {
	if value := os.Getenv("AUDIT_FILE"); value != "" {
		c.File = value
	}
	if value := os.Getenv("AUDIT_URL"); value != "" {
		c.URL = value
	}
}
