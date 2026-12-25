package keychain

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// Possessor: everything. Same user: view, read, search, write and set
// attributes, so other login sessions of this user can use and remove it.
const keyPerm = 0x3f2f0000

func description(key string) string { return service + ":" + key }

func fallbackSet(key, value string, ttl time.Duration) error {
	id, err := unix.AddKey("user", description(key), []byte(value), unix.KEY_SPEC_USER_KEYRING)
	if err != nil {
		return fmt.Errorf("kernel keyring: %w", err)
	}
	fail := func(err error) error {
		_, _ = unix.KeyctlInt(unix.KEYCTL_UNLINK, id, unix.KEY_SPEC_USER_KEYRING, 0, 0)
		return fmt.Errorf("kernel keyring: %w", err)
	}
	// Set the expiry first: a secret must not outlive its limit.
	if _, err := unix.KeyctlInt(unix.KEYCTL_SET_TIMEOUT, id, max(1, int(ttl.Seconds())), 0, 0); err != nil {
		return fail(err)
	}
	if err := unix.KeyctlSetperm(id, keyPerm); err != nil {
		return fail(err)
	}
	return nil
}

func find(key string) (int, error) {
	id, err := unix.KeyctlSearch(unix.KEY_SPEC_USER_KEYRING, "user", description(key), 0)
	if errors.Is(err, unix.ENOKEY) || errors.Is(err, unix.EKEYEXPIRED) || errors.Is(err, unix.EKEYREVOKED) {
		return 0, ErrNotFound
	}
	if err != nil {
		return 0, fmt.Errorf("kernel keyring: %w", err)
	}
	return id, nil
}

func fallbackGet(key string) (string, error) {
	id, err := find(key)
	if err != nil {
		return "", err
	}
	buf := make([]byte, 32*1024)
	n, err := unix.KeyctlBuffer(unix.KEYCTL_READ, id, buf, 0)
	if err != nil {
		return "", fmt.Errorf("kernel keyring: %w", err)
	}
	return string(buf[:min(n, len(buf))]), nil
}

func fallbackDelete(key string) error {
	id, err := find(key)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := unix.KeyctlInt(unix.KEYCTL_UNLINK, id, unix.KEY_SPEC_USER_KEYRING, 0, 0); err != nil {
		return fmt.Errorf("kernel keyring: %w", err)
	}
	return nil
}
