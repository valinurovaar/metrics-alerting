// Package buildinfo prints application build metadata in a common format.
package buildinfo

import "fmt"

// Print writes the version, date, and commit to stdout on three separate lines.
// Each empty value is displayed as N/A; supplied values are left unchanged.
func Print(version, date, commit string) {
	fmt.Printf("Build version: %s\nBuild date: %s\nBuild commit: %s\n",
		valueOrNA(version), valueOrNA(date), valueOrNA(commit))
}

func valueOrNA(value string) string {
	if value == "" {
		return "N/A"
	}
	return value
}
