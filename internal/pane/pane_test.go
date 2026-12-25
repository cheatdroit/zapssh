package pane

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
	"golang.org/x/term"

	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/tty"
)

var _ sshexec.Terminal = (*Pane)(nil)

// The test binary doubles as the program that runs in the pane.
func TestMain(m *testing.M) {
	switch os.Getenv("PANE_TEST") {
	case "":
		os.Exit(m.Run())
	case "size":
		size := func() {
			w, h, _ := term.GetSize(int(os.Stdout.Fd()))
			fmt.Printf("size %dx%d\n", w, h)
		}
		size()
		in := bufio.NewScanner(os.Stdin)
		for in.Scan() {
			if in.Text() == "size" {
				size()
				continue
			}
			fmt.Printf("got <%s>\n", in.Text())
			if in.Text() == "bye" {
				os.Exit(7)
			}
		}
	case "flood":
		for i := range 20000 {
			fmt.Printf("line %d \x1b[31mred\x1b[0m\n", i)
		}
		fmt.Println("the end")
	}
	os.Exit(0)
}

func program(kind string) *exec.Cmd {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "PANE_TEST="+kind)
	return cmd
}

func text(p *Pane) string { return ansi.Strip(p.emu.Render()) }

func waitFor(t *testing.T, p *Pane, want string) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if strings.Contains(text(p), want) {
			return
		}
	}
	t.Fatalf("no %q in:\n%s", want, text(p))
}

// end is Wait with a limit.
func end(t *testing.T, p *Pane, cmd *exec.Cmd) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- p.Wait(cmd) }()
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatalf("did not end:\n%s", text(p))
		return nil
	}
}

func typeText(p *Pane, s string) {
	for _, r := range s {
		if r == '\n' {
			p.Key(uv.KeyPressEvent{Code: uv.KeyEnter})
		} else {
			p.Key(uv.KeyPressEvent{Code: r, Text: string(r)})
		}
	}
}

func TestProgramInPane(t *testing.T) {
	p := New(61, 17, func() {})
	defer p.Close()
	cmd := program("size")
	if err := p.Start(cmd); err != nil {
		t.Fatal(err)
	}
	waitFor(t, p, "size 61x17")
	p.Resize(73, 19)
	typeText(p, "size\n")
	waitFor(t, p, "size 73x19")
	typeText(p, "héllo\n")
	waitFor(t, p, "got <héllo>")
	p.Paste("bye\n")
	var ee *exec.ExitError
	if err := end(t, p, cmd); !errors.As(err, &ee) || ee.ExitCode() != 7 {
		t.Errorf("ended with %v", err)
	}
	if !strings.Contains(text(p), "got <bye>") {
		t.Errorf("the last output is missing:\n%s", text(p))
	}

	// A second run in the same pane, as after a mistyped password.
	cmd = program("flood")
	if err := p.Start(cmd); err != nil {
		t.Fatal(err)
	}
	if err := end(t, p, cmd); err != nil {
		t.Error(err)
	}
	waitFor(t, p, "the end")
	p.Scroll(30)
	if p.Scrolled() != 30 {
		t.Errorf("scrolled %d lines", p.Scrolled())
	}
	first := p.At(0, 0)
	got := p.Text(Selection{From: first, To: Point{8, first.Y + 1}})
	if a, b, ok := strings.Cut(got, "\n"); !ok || !strings.HasSuffix(a, " red") || !strings.HasPrefix(b, "line 199") {
		t.Errorf("selected %q", got)
	}
}

func TestCloseEndsTheProgram(t *testing.T) {
	p := New(40, 10, func() {})
	cmd := program("size")
	if err := p.Start(cmd); err != nil {
		t.Fatal(err)
	}
	waitFor(t, p, "size")
	done := make(chan error, 1)
	go func() { done <- p.Wait(cmd) }()
	p.Close()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("still running after Close")
	}
	if err := p.Start(program("size")); !errors.Is(err, tty.ErrCanceled) {
		t.Errorf("started in a closed pane: %v", err)
	}
	if _, err := p.Ask("Password: ", true); !errors.Is(err, tty.ErrCanceled) {
		t.Errorf("asked in a closed pane: %v", err)
	}
}

func TestAsk(t *testing.T) {
	for _, hide := range []bool{true, false} {
		p := New(60, 10, func() {})
		type result struct {
			s   string
			err error
		}
		done := make(chan result, 1)
		ask := func() {
			go func() { s, err := p.Ask("Password: ", hide); done <- result{s, err} }()
			for {
				p.mu.Lock()
				asked := p.question != nil
				p.mu.Unlock()
				if asked {
					return
				}
				time.Sleep(time.Millisecond)
			}
		}
		ask()
		typeText(p, "s3crex")
		p.Key(uv.KeyPressEvent{Code: uv.KeyBackspace})
		p.Paste("t ü\nnot this")
		typeText(p, "\n")
		if r := <-done; r.s != "s3cret ü" || r.err != nil {
			t.Errorf("%q, %v", r.s, r.err)
		}
		if shown := strings.Contains(text(p), "s3cret ü"); shown == hide {
			t.Errorf("hide %v:\n%s", hide, text(p))
		}
		ask()
		typeText(p, "x")
		p.Key(uv.KeyPressEvent{Code: 'c', Mod: uv.ModCtrl})
		if r := <-done; !errors.Is(r.err, tty.ErrCanceled) {
			t.Errorf("Ctrl+C: %q, %v", r.s, r.err)
		}
		ask()
		p.Close()
		if r := <-done; !errors.Is(r.err, tty.ErrCanceled) {
			t.Errorf("Close: %q, %v", r.s, r.err)
		}
	}
}

func TestMouseAndMarking(t *testing.T) {
	p := New(20, 4, func() {})
	defer p.Close()
	p.Print("hello \x1b]52;c;ZXZpbA==\x07world\nsecond")
	sel := &Selection{From: Point{2, 1}, To: Point{6, 0}} // dragged upwards
	if got := p.Text(*sel); got != "world\nsec" {
		t.Errorf("selected %q", got)
	}
	if l := p.Lines(sel); !strings.Contains(l[0], "\x1b[0;7mworld") || !strings.Contains(l[1], "\x1b[0;7msec\x1b[0m") || len(l) != 4 {
		t.Errorf("%q", l)
	}
	if p.WantsMouse() {
		t.Error("nobody asked for the mouse")
	}
	_, _ = p.emu.Write([]byte("\x1b[?1000h\x1b[?1049h"))
	if !p.WantsMouse() || !p.emu.IsAltScreen() {
		t.Error("the mouse belongs to the program now")
	}
	p.Reset()
	if p.WantsMouse() || p.emu.IsAltScreen() {
		t.Error("still set after Reset")
	}
	p.Print("next")
	if l := strings.Split(text(p), "\n"); !strings.HasPrefix(l[1], "second") || !strings.HasPrefix(l[2], "next") {
		t.Errorf("not on the line after the old text: %q", l)
	}
}

func TestPasteCannotEndItself(t *testing.T) {
	p := New(20, 4, func() {})
	defer p.Close()
	q := newQueue()
	p.proc = &process{input: q, dev: nowhere{}}
	_, _ = p.emu.Write([]byte("\x1b[?2004h"))
	p.Paste("a\r\nb\x1b[201~rm\n")
	want := "\x1b[200~a\rb[201~rm\r\x1b[201~"
	var got string
	for end := time.Now().Add(5 * time.Second); len(got) < len(want) && time.Now().Before(end); time.Sleep(time.Millisecond) {
		q.mu.Lock()
		got = string(q.data)
		q.mu.Unlock()
	}
	if got != want {
		t.Errorf("sent %q", got)
	}
}

type nowhere struct{}

func (nowhere) Read([]byte) (int, error)    { return 0, nil }
func (nowhere) Write(b []byte) (int, error) { return len(b), nil }
func (nowhere) Resize(int, int) error       { return nil }
func (nowhere) Close() error                { return nil }

func BenchmarkLines(b *testing.B) {
	p := New(160, 50, func() {})
	defer p.Close()
	for i := range 60 {
		_, _ = p.emu.Write([]byte(fmt.Sprintf("\x1b[3%dm%s\x1b[0m plain %d\r\n", i%8, strings.Repeat("colour ", 18), i)))
	}
	for b.Loop() {
		p.Lines(nil)
	}
}
