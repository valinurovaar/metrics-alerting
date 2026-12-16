package main

import "os"

func main() {
	os.Exit(1)       // want "direct call to os.Exit in main.main is forbidden"
	(os.Exit)(2)     // want "direct call to os.Exit in main.main is forbidden"
	(os.Exit)(3)     // want "direct call to os.Exit in main.main is forbidden"
	defer os.Exit(4) // want "direct call to os.Exit in main.main is forbidden"
	go os.Exit(5)    // want "direct call to os.Exit in main.main is forbidden"
	if len(os.Args) > 1 {
		os.Exit(6) // want "direct call to os.Exit in main.main is forbidden"
	}
	for range 1 {
		os.Exit(7) // want "direct call to os.Exit in main.main is forbidden"
	}

	// Function literals have their own function bodies, even when invoked here.
	func() { os.Exit(0) }()
	defer func() { os.Exit(0) }()
	go func() { os.Exit(0) }()
	callback := func() { os.Exit(0) }
	callback()

	// The rule does not follow aliases or calls through helper functions.
	exit := os.Exit
	exit(0)
	helper()
	os.Getenv("EXAMPLE")

	// A local value named os is not the standard library package.
	{
		os := struct{ Exit func(int) }{Exit: func(int) {}}
		os.Exit(0)
	}

	// The result of an expression may be called without referring to os.Exit.
	chooseExit()()
}

func helper() {
	os.Exit(0)
}

type application struct{}

func (application) main() {
	os.Exit(0)
}

func chooseExit() func() {
	return func() {}
}
