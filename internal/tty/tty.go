// Package tty asks the person at the terminal, even when standard input or
// output is redirected.
package tty

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"golang.org/x/term"
)

// ErrNoTerminal means nobody can be asked.
var ErrNoTerminal = errors.New("no terminal to ask on")

var (
	mu      sync.Mutex
	restore func()
)

// Ask shows prompt and returns one line. Typing is invisible when hide is set.
func Ask(prompt string, hide bool) (string, error) {
	in, out, err := open()
	if err != nil {
		return "", ErrNoTerminal
	}
	defer in.Close()
	if out != in {
		defer out.Close()
	}
	fd := int(in.Fd())
	if !term.IsTerminal(fd) {
		return "", ErrNoTerminal
	}
	fmt.Fprint(out, prompt)
	if !hide {
		line, err := bufio.NewReader(in).ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	old, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	mu.Lock()
	restore = func() { _ = term.Restore(fd, old); fmt.Fprintln(out) }
	mu.Unlock()
	b, err := term.ReadPassword(fd)
	mu.Lock()
	restore = nil
	mu.Unlock()
	fmt.Fprintln(out)
	return string(b), err
}

// Restore makes typing visible again if a hidden question was interrupted.
func Restore() {
	mu.Lock()
	defer mu.Unlock()
	if restore != nil {
		restore()
		restore = nil
	}
}
