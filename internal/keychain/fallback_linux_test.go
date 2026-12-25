package keychain

import (
	"errors"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestKernelKeyring(t *testing.T) {
	const key = "unit-test"
	if err := fallbackSet(key, "one", time.Hour); err != nil {
		if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EPERM) {
			t.Skip("kernel keyring is blocked here:", err)
		}
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fallbackDelete(key) })
	if err := fallbackSet(key, "two", time.Second); err != nil {
		t.Fatal("replace:", err)
	}
	if v, err := fallbackGet(key); err != nil || v != "two" {
		t.Fatalf("got %q, %v", v, err)
	}
	time.Sleep(1500 * time.Millisecond)
	if _, err := fallbackGet(key); !errors.Is(err, ErrNotFound) {
		t.Errorf("after expiry: %v", err)
	}
	if err := fallbackSet(key, "three", time.Hour); err != nil {
		t.Fatal(err)
	}
	if err := fallbackDelete(key); err != nil {
		t.Fatal(err)
	}
	if _, err := fallbackGet(key); !errors.Is(err, ErrNotFound) {
		t.Errorf("after delete: %v", err)
	}
}
