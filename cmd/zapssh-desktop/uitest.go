//go:build uitest && (windows || desktop)

package main

// The page of this build can be used by a test. Never publish it.
func init() { browserArgs = []string{"--remote-debugging-port=9333"} }
