// Command beacon is a desktop alert daemon, tray icon and CLI for Linux and
// macOS.
package main

import (
	"errors"
	"fmt"
	"os"
)

// exitError ends the process with its own status. An empty msg prints nothing.
type exitError struct {
	code int
	msg  string
}

func (e *exitError) Error() string { return e.msg }

func main() {
	err := rootCmd.Execute()
	if err == nil {
		return
	}
	var ee *exitError
	if !errors.As(err, &ee) {
		fmt.Fprintln(os.Stderr, "beacon:", err)
		os.Exit(1)
	}
	if ee.msg != "" {
		fmt.Fprintln(os.Stderr, "beacon:", ee.msg)
	}
	os.Exit(ee.code)
}
