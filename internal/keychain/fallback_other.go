//go:build !linux

package keychain

import (
	"errors"
	"time"
)

func fallbackSet(string, string, time.Duration) error {
	return errors.New("no other keychain available")
}
func fallbackGet(string) (string, error) { return "", ErrNotFound }
func fallbackDelete(string) error        { return nil }
