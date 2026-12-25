package cli

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/cheatdroit/zapssh/internal/tty"
)

// input gets answers from the person at the terminal, or one per line from
// standard input when a script provides them.
type input struct {
	piped *bufio.Reader // nil at a terminal
}

func newInput(cmd *cobra.Command) *input {
	r := cmd.InOrStdin()
	if f, ok := r.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		return &input{}
	}
	return &input{bufio.NewReader(r)}
}

func (in *input) line(prompt string) (string, error) {
	s, err := in.get(prompt, false)
	return strings.TrimSpace(s), err
}

// secret hides typing and keeps spaces.
func (in *input) secret(prompt string) (string, error) { return in.get(prompt, true) }

func (in *input) get(prompt string, hide bool) (string, error) {
	if in.piped == nil {
		return tty.Ask(prompt, hide)
	}
	s, err := in.piped.ReadString('\n')
	if err != nil && (s == "" || !errors.Is(err, io.EOF)) {
		return "", errors.New("no answer given")
	}
	return strings.TrimRight(s, "\r\n"), nil
}

// askOrFlag asks at the terminal, or names the flag to use if there is none.
func askOrFlag(prompt, flag string) (string, error) {
	s, err := tty.Ask(prompt, false)
	if errors.Is(err, tty.ErrNoTerminal) {
		return "", fmt.Errorf("%s is needed", flag)
	}
	return strings.TrimSpace(s), err
}
