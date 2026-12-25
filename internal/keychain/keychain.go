// Package keychain stores small secrets in the operating system's keychain:
// Windows Credential Manager, or Secret Service on Linux. Where Linux has no
// Secret Service it uses the kernel keyring, which is memory only.
// There is deliberately no plaintext file fallback.
package keychain

import (
	"errors"
	"time"

	"github.com/zalando/go-keyring"
)

const service = "velosh"

// ErrNotFound means nothing is stored under the key.
var ErrNotFound = errors.New("not found in keychain")

// Set stores value. ttl limits its life where the store supports expiry.
func Set(key, value string, ttl time.Duration) error {
	err := keyring.Set(service, key, value)
	if err == nil {
		return nil
	}
	if ferr := fallbackSet(key, value, ttl); ferr != nil {
		return errors.Join(err, ferr)
	}
	return nil
}

// Get returns the stored value or ErrNotFound.
func Get(key string) (string, error) {
	if v, err := keyring.Get(service, key); err == nil {
		return v, nil
	}
	return fallbackGet(key)
}

// Delete removes the value from every store. Deleting a missing key is fine.
func Delete(key string) error {
	err := keyring.Delete(service, key)
	ferr := fallbackDelete(key)
	if _, gerr := Get(key); errors.Is(gerr, ErrNotFound) {
		return nil
	}
	return errors.Join(err, ferr)
}
