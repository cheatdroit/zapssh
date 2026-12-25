package tty

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

func ask(prompt string, hide bool) (string, error) {
	in, err := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if err != nil {
		return "", ErrNoTerminal
	}
	defer in.Close()
	out, err := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if err != nil {
		return "", ErrNoTerminal
	}
	defer out.Close()
	fd := in.Fd()
	if !term.IsTerminal(int(fd)) {
		return "", ErrNoTerminal
	}
	// Ctrl+C ends a console read by itself; this covers the other cases.
	end := begin(func() { _ = windows.CancelIoEx(windows.Handle(fd), nil) })
	defer end()
	fmt.Fprint(out, prompt)
	var line string
	if hide {
		var b []byte
		b, err = term.ReadPassword(int(fd))
		line = string(b)
		fmt.Fprintln(out)
	} else {
		line, err = bufio.NewReader(in).ReadString('\n')
	}
	if errors.Is(err, windows.ERROR_OPERATION_ABORTED) {
		return "", ErrCanceled
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	return strings.TrimRight(line, "\r\n"), nil
}

// waitDone gives up after a moment in case a console read cannot be ended.
func waitDone(done <-chan struct{}) {
	select {
	case <-done:
	case <-time.After(time.Second):
	}
}
