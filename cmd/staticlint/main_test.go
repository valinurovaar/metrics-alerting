package main

import (
	"testing"

	"golang.org/x/tools/go/analysis"
	"honnef.co/go/tools/staticcheck"
)

func TestAnalyzers(t *testing.T) {
	checks := analyzers()
	if err := analysis.Validate(checks); err != nil {
		t.Fatalf("invalid analyzer graph: %v", err)
	}
	registered := make(map[string]bool, len(checks))
	for _, check := range checks {
		if registered[check.Name] {
			t.Errorf("duplicate analyzer %q", check.Name)
		}
		registered[check.Name] = true
	}
	for _, check := range staticcheck.Analyzers {
		if !registered[check.Analyzer.Name] {
			t.Errorf("Staticcheck analyzer %s is missing", check.Analyzer.Name)
		}
	}
	for _, name := range []string{"printf", "lostcancel", "waitgroup", "S1000", "ST1005", "QF1006", "bodyclose", "nilerr", "noexit"} {
		if !registered[name] {
			t.Errorf("required analyzer %s is missing", name)
		}
	}
}
