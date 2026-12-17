package noexit

import (
	"testing"

	"golang.org/x/tools/go/analysis/analysistest"
)

func TestAnalyzer(t *testing.T) {
	analysistest.Run(t, analysistest.TestData(), Analyzer,
		"ordinary", "aliased", "dotimport", "library", "fakepackage",
		"harness.test", "user.test", "generated", "othergenerator.test")
}
