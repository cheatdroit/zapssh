package app

import (
	"errors"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/vault"
)

func withReuse(t *testing.T) *world {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Windows OpenSSH has no connection sharing")
	}
	w := setup(t)
	w.cfg.Reuse = nil
	reuseInTest = true
	dir, err := os.MkdirTemp("", "mux") // t.TempDir is too long for a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Cleanup(func() {
		a, _ := Open()
		a.stopReuse("")
		reuseInTest = false
		os.RemoveAll(dir)
	})
	return w
}

func TestReuseShared(t *testing.T) {
	w := withReuse(t)
	a := w.login(t)
	mustList(t, a, false)
	wantOK(t, a, "web")
	n := w.vault.requests.Load()
	best := time.Hour // of a few, as other tests may be using the machine
	for range 5 {
		start := time.Now()
		wantOK(t, a, "uat/web")
		best = min(best, time.Since(start))
	}
	if best > 50*time.Millisecond {
		t.Errorf("reconnecting took %v", best)
	}
	if w.vault.requests.Load() != n || w.web.logins.Load() != 1 {
		t.Errorf("not reused: %d requests, %d logins", w.vault.requests.Load()-n, w.web.logins.Load())
	}
	if code, _, _, err := run(t, a, "web", "exit 7"); code != 7 || err != nil {
		t.Errorf("exit code %d, %v", code, err)
	}
	wantOK(t, a, "inside") // the same server, but another route
	if w.bastion.logins.Load() != 1 || w.web.logins.Load() != 2 {
		t.Errorf("logins: bastion %d, web %d", w.bastion.logins.Load(), w.web.logins.Load())
	}

	// A changed entry must not use the old connection once it is known.
	w.uat()["web"].(map[string]any)["principal"] = "someone-else"
	mustList(t, a, true)
	if code, _, _, err := run(t, a, "web", "hi"); err != nil || code != 255 {
		t.Errorf("changed entry reused: code %d, %v", code, err)
	}

	before := w.web.sessions.Load()
	if err := a.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := run(t, open(t), "inside", "hi"); !errors.Is(err, ErrNotLoggedIn) {
		t.Errorf("after logout: %v", err)
	}
	w.login(t)
	mustList(t, open(t), false)
	wantOK(t, open(t), "inside")
	if w.bastion.logins.Load() != 2 || w.web.sessions.Load() != before+1 {
		t.Errorf("a connection survived logout: %d bastion logins", w.bastion.logins.Load())
	}
}

func TestReusePersonal(t *testing.T) {
	w := withReuse(t)
	w.web.password.Store("right")
	a := open(t)
	s := w.personal("nas", w.web, "")
	add(t, a, s, nil)
	p := &person{answers: map[string][]string{"Password for": {"typo", "right"}}}
	a.ask = p.ask
	if notes := wantOK(t, a, "nas"); !strings.Contains(notes, "saved") || len(p.asked) != 2 {
		t.Errorf("notes %q, questions %q", notes, p.asked)
	}
	wantOK(t, open(t), "nas")
	if w.web.logins.Load() != 1 {
		t.Errorf("%d logins", w.web.logins.Load())
	}
	if err := a.Forget(s); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := run(t, open(t), "nas", "hi"); err == nil {
		t.Error("forget left a connection that needs no password")
	}
}

func TestNewStoredPasswordEndsReuse(t *testing.T) {
	w := withReuse(t)
	w.web.password.Store("right")
	a := w.login(t)
	s := w.personal("old", w.web, "")
	s.Env, s.Auth = "uat", inventory.AuthVaultPassword
	add(t, a, s, &vault.Credential{Password: "right"})
	wantOK(t, a, "old")
	if err := a.Edit(t.Context(), "uat", "old", &vault.Credential{Password: "wrong"}, func(*inventory.Server) {}); err != nil {
		t.Fatal(err)
	}
	if code, _, _, err := run(t, a, "old", "hi"); err != nil || code != 255 {
		t.Errorf("the old connection was used: code %d, %v", code, err)
	}
}

func TestDeadSocketIsReplaced(t *testing.T) {
	w := withReuse(t)
	a := w.login(t)
	mustList(t, a, false)
	r, err := pick(a.Copied(), "web")
	if err != nil || r.target.Env == inventory.Personal {
		t.Fatal(err)
	}
	if err := os.WriteFile(a.reusePath(r), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	wantOK(t, a, "web")
}

func TestReuseCanBeTurnedOff(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	mustList(t, a, false)
	wantOK(t, a, "web")
	wantOK(t, a, "web")
	if w.web.logins.Load() != 2 {
		t.Errorf("%d logins", w.web.logins.Load())
	}
}
