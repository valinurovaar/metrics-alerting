package main

import "os"

// The import path alone does not make a user-written package a test harness.
func main() {
	os.Exit(0) // want "direct call to os.Exit in main.main is forbidden"
}
