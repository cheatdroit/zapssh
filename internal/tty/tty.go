// Package tty asks the person at the terminal, even when standard input or
// output is redirected.
package tty

import (
	"context"
	"errors"
	"fmt"
	"sync"
)

var (
	// ErrNoTerminal means nobody can be asked.
	ErrNoTerminal = errors.New("no terminal to ask on")
	// ErrCanceled means Cancel ended the question.
	ErrCanceled = fmt.Errorf("the question was not answered: %w", context.Canceled)
)

var (
	asking  sync.Mutex // one question at a time
	mu      sync.Mutex
	pending *pendingAsk
)

type pendingAsk struct {
	stop func()
	done chan struct{}
}

// Ask shows prompt and returns one line. Typing is invisible when hide is set.
func Ask(prompt string, hide bool) (string, error) {
	asking.Lock()
	defer asking.Unlock()
	return ask(prompt, hide)
}

// begin makes the current question cancelable until the returned func is called.
func begin(stop func()) (end func()) {
	p := &pendingAsk{stop, make(chan struct{})}
	mu.Lock()
	pending = p
	mu.Unlock()
	return func() {
		mu.Lock()
		pending = nil
		mu.Unlock()
		close(p.done)
	}
}

// Cancel ends a question nobody will answer any more, and waits until it has
// stopped reading and typing is visible again. Without this, it would take
// keys meant for whatever uses the terminal next.
func Cancel() {
	mu.Lock()
	p := pending
	if p != nil {
		p.stop()
	}
	mu.Unlock()
	if p != nil {
		waitDone(p.done)
	}
}
