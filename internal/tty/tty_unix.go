//go:build !windows

package tty

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/unix"
)

func ask(prompt string, hide bool) (string, error) {
	f, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return "", ErrNoTerminal
	}
	defer f.Close()
	return askOn(f, prompt, hide)
}

// askOn never calls f.Fd, which would make reads impossible to interrupt.
func askOn(f *os.File, prompt string, hide bool) (string, error) {
	raw, err := f.SyscallConn()
	if err != nil {
		return "", err
	}
	control := func(do func(fd int) error) error {
		var inner error
		if err := raw.Control(func(fd uintptr) { inner = do(int(fd)) }); err != nil {
			return err
		}
		return inner
	}
	var old *unix.Termios
	if err := control(func(fd int) (err error) {
		old, err = unix.IoctlGetTermios(fd, getTermios)
		return err
	}); err != nil {
		return "", ErrNoTerminal
	}
	if err := f.SetReadDeadline(time.Time{}); err != nil {
		return "", fmt.Errorf("this terminal cannot be asked safely: %w", err)
	}
	end := begin(func() { _ = f.SetReadDeadline(time.Unix(1, 0)) })
	defer end() // after typing is visible again

	if hide {
		quiet := *old
		quiet.Lflag &^= unix.ECHO
		quiet.Lflag |= unix.ICANON | unix.ISIG
		quiet.Iflag |= unix.ICRNL
		if err := control(func(fd int) error { return unix.IoctlSetTermios(fd, setTermios, &quiet) }); err != nil {
			return "", err
		}
		defer func() {
			_ = control(func(fd int) error { return unix.IoctlSetTermios(fd, setTermios, old) })
			fmt.Fprintln(f)
		}()
	}
	fmt.Fprint(f, prompt)
	line, err := bufio.NewReader(f).ReadString('\n')
	if errors.Is(err, os.ErrDeadlineExceeded) {
		return "", ErrCanceled
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

func waitDone(done <-chan struct{}) { <-done }
