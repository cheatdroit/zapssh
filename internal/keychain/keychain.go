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

// Set stores value. lasting is false when it is only in the kernel keyring,
// where it disappears after ttl or a restart.
func Set(key, value string, ttl time.Duration) (lasting bool, err error) {
	if err = keyring.Set(service, key, value); err == nil {
		_ = fallbackDelete(key) // an older value must not resurface
		return true, nil
	}
	if ferr := fallbackSet(key, value, ttl); ferr != nil {
		return false, errors.Join(err, ferr)
	}
	return false, nil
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
