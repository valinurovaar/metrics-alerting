package main

import process "os"

func main() {
	process.Exit(1)         // want "direct call to os.Exit in main.main is forbidden"
	defer (process.Exit)(2) // want "direct call to os.Exit in main.main is forbidden"
	go (process.Exit)(3)    // want "direct call to os.Exit in main.main is forbidden"
	process.Getenv("EXAMPLE")
}
