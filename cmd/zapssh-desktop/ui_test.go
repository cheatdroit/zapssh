//go:build uitest

package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/cheatdroit/zapssh/internal/sshtest"
)

// TestUI uses the program as a person would. The program must already run, and be
// built with the tag uitest; see .github/workflows/ci.yml. Pictures are written
// to UI_TEST_PICTURES.
func TestUI(t *testing.T) {
	p := open(t, "127.0.0.1:9333")
	server := sshtest.Start(t, nil, "")
	server.Password.Store("right")
	server.Report.Store("=host\nuitest\n=cpu\ncpu 1 0 0 3 0\n=uptime\n1\n=end\n=cpu\ncpu 2 0 0 6 0\n=memory\nMemTotal: 4000000 kB\nMemAvailable: 3000000 kB\n=uptime\n2\n=end\n")

	p.await("the page", `document.querySelector('.home h1')?.textContent === 'Add your first server'`)
	p.picture("1-start")

	p.do(`document.querySelector('.choice.main').click()`)
	p.await("the form", `document.querySelector('#server-name')`)
	for id, value := range map[string]string{"name": "box", "host": "127.0.0.1", "port": fmt.Sprint(server.Port), "user": "deploy"} {
		p.do(fmt.Sprintf(`document.querySelector('#server-%s').value = %q`, id, value))
	}
	p.do(`document.querySelector('dialog .btn.main').click()`)

	p.await("the question about the server", `document.querySelector('.notice')?.textContent.includes('SHA256:')`)
	p.picture("2-question")
	p.press("Enter")
	p.await("the question for the password", `document.querySelector('.notice input[type=password]')`)
	p.write("wrong")
	p.press("Enter")
	p.await("the refusal", `document.querySelector('.notice .error')`)
	p.write("right")
	p.press("Enter")
	p.await("the session", `document.querySelector('.tab i.ready') && !document.querySelector('.notice')`)
	time.Sleep(500 * time.Millisecond)
	p.write("hello from the window")
	p.press("Enter")
	server.Await(t, "hello from the window")
	time.Sleep(500 * time.Millisecond) // to be drawn
	p.picture("3-session")

	p.await("how busy the server is", `document.querySelector('#foot').textContent.includes('uitest25%')`)
	p.picture("4-monitor")

	// Its password is saved now, so a second session asks nothing.
	p.do(`document.querySelector('#split').click()`)
	p.do(`document.querySelector('.menu button').click()`)
	p.await("a second session", `document.querySelectorAll('.pane').length === 2 && !document.querySelector('.notice') && document.querySelector('.tab i.ready')`)
	time.Sleep(time.Second)
	p.write("hello from the second")
	p.press("Enter")
	server.Await(t, "hello from the second")
	time.Sleep(500 * time.Millisecond)
	p.picture("5-split")
	want := int32(4) // a wrong one, the right one, and the saved one twice: for the line below and the second session
	if runtime.GOOS == "linux" {
		want = 2 // the others use the connection of the first
	}
	if n := server.Tries.Load(); n != want {
		t.Errorf("%d passwords were tried, want %d", n, want)
	}

	// Leaving with exit closes a session.
	p.write("exit")
	p.press("Enter")
	p.await("one session less", `document.querySelectorAll('.pane').length === 1`)
	if len(p.errors) > 0 {
		t.Errorf("errors on the page: %q", p.errors)
	}
}

// page is the page of the program, through the browser's debugging protocol.
type page struct {
	t      *testing.T
	conn   *websocket.Conn
	id     int
	errors []string
}

func open(t *testing.T, debugger string) *page {
	t.Helper()
	last := "the debugger did not answer"
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		r, err := http.Get("http://" + debugger + "/json/list")
		if err != nil {
			last = err.Error()
			continue
		}
		var targets []struct {
			Type, URL            string
			WebSocketDebuggerURL string
		}
		err = json.NewDecoder(r.Body).Decode(&targets)
		r.Body.Close()
		last = fmt.Sprint(targets)
		for _, target := range targets {
			if err != nil || target.Type != "page" || !strings.HasPrefix(target.URL, "http") {
				continue
			}
			conn, _, err := websocket.Dial(t.Context(), target.WebSocketDebuggerURL, nil)
			if err != nil {
				t.Fatal(err)
			}
			conn.SetReadLimit(-1)
			t.Cleanup(func() { conn.CloseNow() })
			p := &page{t: t, conn: conn}
			p.call("Runtime.enable", nil)
			return p
		}
	}
	t.Fatalf("the program's page did not open: %s", last)
	return nil
}

func (p *page) call(method string, params any) json.RawMessage {
	p.t.Helper()
	ctx, cancel := context.WithTimeout(p.t.Context(), 20*time.Second)
	defer cancel()
	p.id++
	b, _ := json.Marshal(map[string]any{"id": p.id, "method": method, "params": params})
	if err := p.conn.Write(ctx, websocket.MessageText, b); err != nil {
		p.t.Fatal(err)
	}
	for {
		_, b, err := p.conn.Read(ctx)
		if err != nil {
			p.t.Fatal(method, err)
		}
		var m struct {
			ID     int
			Method string
			Params json.RawMessage
			Result json.RawMessage
			Error  *struct{ Message string }
		}
		_ = json.Unmarshal(b, &m)
		if m.Method == "Runtime.exceptionThrown" {
			p.errors = append(p.errors, string(m.Params))
		}
		if m.ID == p.id {
			if m.Error != nil {
				p.t.Fatal(method, m.Error.Message)
			}
			return m.Result
		}
	}
}

// do runs JavaScript and returns whether its value is true.
func (p *page) do(code string) bool {
	p.t.Helper()
	var r struct {
		Result struct{ Value bool }
		Error  json.RawMessage `json:"exceptionDetails"`
	}
	_ = json.Unmarshal(p.call("Runtime.evaluate", map[string]any{"expression": "!!(" + code + ")", "returnByValue": true}), &r)
	if r.Error != nil {
		p.t.Fatalf("%s: %s", code, r.Error)
	}
	return r.Result.Value
}

func (p *page) await(what, code string) {
	p.t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !p.do(code); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			p.picture("failed")
			p.t.Fatalf("%s did not come; errors on the page: %q", what, p.errors)
		}
	}
}

func (p *page) write(text string) {
	p.call("Input.insertText", map[string]any{"text": text})
}

func (p *page) press(key string) {
	for _, kind := range []string{"keyDown", "keyUp"} {
		p.call("Input.dispatchKeyEvent", map[string]any{"type": kind, "key": key, "code": key, "windowsVirtualKeyCode": 13, "text": "\r"})
	}
}

func (p *page) picture(name string) {
	dir := os.Getenv("UI_TEST_PICTURES")
	if dir == "" {
		return
	}
	var r struct{ Data string }
	_ = json.Unmarshal(p.call("Page.captureScreenshot", nil), &r)
	b, err := base64.StdEncoding.DecodeString(r.Data)
	if err == nil {
		err = os.WriteFile(dir+"/"+name+".png", b, 0o600)
	}
	if err != nil {
		p.t.Error(err)
	}
}
