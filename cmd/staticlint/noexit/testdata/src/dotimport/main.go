package main

import . "os"

func main() {
	Exit(1)         // want "direct call to os.Exit in main.main is forbidden"
	defer (Exit)(2) // want "direct call to os.Exit in main.main is forbidden"
	go Exit(3)      // want "direct call to os.Exit in main.main is forbidden"

	// A shadowed identifier must not be confused with the imported function.
	{
		Exit := func(int) {}
		Exit(0)
	}
}
