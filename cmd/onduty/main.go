// Command onduty diagnoses (and, later, safely fixes) a plain Linux server.
package main

import (
	"fmt"
	"os"
)

func main() {
	if err := newRootCmd().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "onduty:", err)
		os.Exit(1)
	}
}
