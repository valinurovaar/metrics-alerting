package library

import "os"

// A function named main in a different package is outside the rule.
func main() {
	os.Exit(0)
}
