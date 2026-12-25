package tty

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// terminal returns the two ends of a new terminal: keyboard/screen, and the
// side programs use.
func terminal(t *testing.T) (user *os.File, open func() *os.File) {
	t.Helper()
	user, err := os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		t.Skip(err)
	}
	t.Cleanup(func() { user.Close() })
	var n int
	raw, _ := user.SyscallConn()
	_ = raw.Control(func(fd uintptr) {
		if err = unix.IoctlSetPointerInt(int(fd), unix.TIOCSPTLCK, 0); err == nil {
			n, err = unix.IoctlGetInt(int(fd), unix.TIOCGPTN)
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return user, func() *os.File {
		f, err := os.OpenFile(fmt.Sprintf("/dev/pts/%d", n), os.O_RDWR|unix.O_NOCTTY, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { f.Close() })
		return f
	}
}

func echoes(t *testing.T, f *os.File) bool {
	t.Helper()
	var tio *unix.Termios
	raw, _ := f.SyscallConn()
	_ = raw.Control(func(fd uintptr) { tio, _ = unix.IoctlGetTermios(int(fd), unix.TCGETS) })
	return tio.Lflag&unix.ECHO != 0
}

func readUntil(t *testing.T, f *os.File, want string) string {
	t.Helper()
	_ = f.SetReadDeadline(time.Now().Add(5 * time.Second))
	var got strings.Builder
	b := make([]byte, 256)
	for !strings.Contains(got.String(), want) {
		n, err := f.Read(b)
		if err != nil {
			t.Fatalf("waiting for %q: %v, got %q", want, err, got.String())
		}
		got.Write(b[:n])
	}
	return got.String()
}

func TestAsk(t *testing.T) {
	user, open := terminal(t)
	for _, hide := range []bool{true, false} {
		f := open()
		got := make(chan string, 1)
		go func() {
			s, err := askOn(f, "Question: ", hide)
			got <- fmt.Sprint(s, err)
		}()
		readUntil(t, user, "Question: ")
		if echoes(t, f) == hide {
			t.Errorf("hide=%v but echo=%v", hide, !hide)
		}
		fmt.Fprint(user, "an swer\n")
		if s := <-got; s != "an swer<nil>" {
			t.Errorf("got %q", s)
		}
		if out := readUntil(t, user, "\n"); strings.Contains(out, "swer") == hide {
			t.Errorf("hide=%v, screen %q", hide, out)
		}
	}
}

// A canceled question must not take keys from the next program.
func TestCancelStopsReading(t *testing.T) {
	user, open := terminal(t)
	f, next := open(), open()
	got := make(chan error, 1)
	go func() {
		_, err := askOn(f, "Password: ", true)
		got <- err
	}()
	readUntil(t, user, "Password: ")
	Cancel()
	if !echoes(t, next) {
		t.Error("typing is still hidden after Cancel")
	}
	fmt.Fprint(user, "dead\n")
	if s := readUntil(t, next, "\n"); s != "dead\n" {
		t.Errorf("the next program read %q", s)
	}
	if err := <-got; !errors.Is(err, ErrCanceled) {
		t.Errorf("%v", err)
	}
	Cancel() // nothing pending
}
