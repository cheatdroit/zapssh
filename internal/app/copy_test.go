package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"

	"velosh/internal/vault"
)

func (w *world) uat() map[string]any {
	return w.vault.inventory["uat"].(map[string]any)["servers"].(map[string]any)
}

func mustList(t *testing.T, a *App, refresh bool) List {
	t.Helper()
	l, err := a.Servers(t.Context(), refresh)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestListUsesCopy(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	first := mustList(t, a, false)

	n := w.vault.requests.Load()
	again, err := Open() // as a new command would
	if err != nil {
		t.Fatal(err)
	}
	if got := mustList(t, again, false); len(got.Servers) != len(first.Servers) || w.vault.requests.Load() != n {
		t.Errorf("second list: %d servers, %d requests to Vault", len(got.Servers), w.vault.requests.Load()-n)
	}

	delete(w.uat(), "wrong")
	if got := mustList(t, a, true); len(got.Servers) != len(first.Servers)-1 {
		t.Errorf("refresh returned %d servers", len(got.Servers))
	}

	// An old copy is refreshed without being asked.
	data, _ := os.ReadFile(a.copy.path)
	var f copyFile
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	f.Saved = time.Now().Add(-copyAge - time.Second)
	data, _ = json.Marshal(f)
	if err := os.WriteFile(a.copy.path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	n = w.vault.requests.Load()
	mustList(t, a, false)
	if w.vault.requests.Load() == n {
		t.Error("an old copy was not refreshed")
	}

	w.stop()
	if got := mustList(t, a, true); len(got.Warnings) != 1 || !errors.Is(got.Warnings[0], vault.ErrUnreachable) || len(got.Servers) == 0 {
		t.Errorf("Vault down: %d servers, warnings %v", len(got.Servers), got.Warnings)
	}
}

func TestCopyIsPrivateAndRemoved(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	mustList(t, a, false)
	st, err := os.Stat(a.copy.path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Errorf("mode %o", st.Mode().Perm())
	}
	if copyFor(w.cfg, "asha").path == copyFor(w.cfg, "ben").path {
		t.Error("two users share a copy")
	}
	if err := a.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.copy.path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("copy still exists after logout: %v", err)
	}
}

// The certificate must be requested without waiting for the server's entry.
// Here the entry is held back until the certificate request arrives.
func TestConnectAsksInParallel(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	mustList(t, a, false)
	signing := make(chan struct{})
	w.vault.hook = func(path string) {
		switch {
		case path == "ssh/sign/uat":
			close(signing)
		case strings.HasSuffix(path, "inventory/uat"):
			select {
			case <-signing:
			case <-time.After(5 * time.Second):
				t.Error("the certificate was not requested in parallel")
			}
		}
	}
	n := w.vault.requests.Load()
	if code, out, stderr, err := run(t, a, "web", "hi"); err != nil || code != 0 || out != "ran: hi" {
		t.Fatalf("code %d, output %q, err %v, %s", code, out, err, stderr)
	}
	if got := w.vault.requests.Load() - n; got != 2 {
		t.Errorf("%d requests to Vault, want 2", got)
	}
}

// A stale copy must never decide where a connection goes.
func TestStaleCopyIsNotTrusted(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	mustList(t, a, false)

	// "wrong" is refused by the server until its entry is corrected in Vault.
	w.uat()["wrong"].(map[string]any)["principal"] = "uat-deploy"
	if code, out, stderr, err := run(t, a, "wrong", "hi"); err != nil || code != 0 || out != "ran: hi" {
		t.Errorf("changed entry: code %d, output %q, err %v, %s", code, out, err, stderr)
	}

	// A changed bastion counts as a change too.
	mustList(t, a, true)
	w.uat()["gateway"].(map[string]any)["host_key"] = w.web.hostKey
	if code, _, stderr, err := run(t, a, "inside", "hi"); err != nil || code != 255 || !strings.Contains(stderr, "Host key verification failed") {
		t.Errorf("changed bastion: code %d, err %v, %s", code, err, stderr)
	}

	mustList(t, a, true)
	before := w.web.sessions.Load()
	delete(w.uat(), "web")
	if _, _, _, err := run(t, a, "web", "hi"); !errors.Is(err, errNoServer) {
		t.Errorf("removed server: %v", err)
	}

	mustList(t, a, true)
	w.vault.inventory["uat"] = nil // access removed
	if _, _, _, err := run(t, a, "uat/wrong", "hi"); err == nil || !strings.Contains(err.Error(), "isn't allowed to use uat") {
		t.Errorf("access removed: %v", err)
	}
	if w.web.sessions.Load() != before {
		t.Error("a refused connection still ran a command")
	}
	if _, _, ok := a.copy.load(); ok {
		t.Error("the copy survived losing access")
	}
}

func TestDamagedCopyIsIgnored(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	want := len(mustList(t, a, false).Servers)
	for _, bad := range []string{"", "{", `{"version":9}`,
		`{"version":1,"saved":"2999-01-01T00:00:00Z","environments":{}}`,
		fmt.Sprintf(`{"version":1,"saved":%q,"environments":{"uat":{"version":1,"servers":{"x":{"host":"-oProxyCommand=evil"}}}}}`, time.Now().Format(time.RFC3339))} {
		if err := os.WriteFile(a.copy.path, []byte(bad), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := mustList(t, a, false); len(got.Servers) != want {
			t.Errorf("copy %q: got %d servers", bad, len(got.Servers))
		}
	}
}

func BenchmarkLoadCopy1000(b *testing.B) {
	servers := map[string]any{}
	for i := range 1000 {
		servers[fmt.Sprintf("web-%04d", i)] = map[string]any{"host": "10.0.0.1", "user": "deploy",
			"auth": "certificate", "principal": "uat-deploy", "host_key": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAICsAoUj+lM3IDiSHN/3dWdHHgSFZWzM1vKdzKpPE0UIS"}
	}
	raw, _ := json.Marshal(map[string]any{"version": 1, "servers": servers})
	l := listCopy{b.TempDir() + "/copy.json"}
	l.save(map[string]json.RawMessage{"uat": raw})
	for b.Loop() {
		if list, _, ok := l.load(); !ok || len(list) != 1000 {
			b.Fatal("load failed")
		}
	}
}
