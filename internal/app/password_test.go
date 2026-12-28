package app

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/keychain"
	"github.com/cheatdroit/zapssh/internal/pane"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/sshtest"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// person answers questions like someone at the terminal.
type person struct {
	answers map[string][]string // by text the question contains
	asked   []string
}

func (p *person) ask(prompt string, _ bool) (string, error) {
	p.asked = append(p.asked, prompt)
	for k, list := range p.answers {
		if strings.Contains(prompt, k) && len(list) > 0 {
			p.answers[k] = list[1:]
			return list[0], nil
		}
	}
	return "", errors.New("unexpected question: " + prompt)
}

func (w *world) personal(name string, s *sshtest.Server, bastion string) inventory.Server {
	return inventory.Server{Env: inventory.Personal, Name: name, Host: "127.0.0.1", Port: s.Port,
		User: "deploy", Auth: inventory.AuthPassword, HostKey: s.HostKey, Bastion: bastion}
}

func add(t *testing.T, a *App, s inventory.Server, cred *vault.Credential) {
	t.Helper()
	if err := a.Add(t.Context(), s, cred); err != nil {
		t.Fatal(err)
	}
}

func wantOK(t *testing.T, a *App, name string) string {
	t.Helper()
	code, out, stderr, err := run(t, a, name, "hi")
	if err != nil || code != 0 || out != "ran: hi" {
		t.Fatalf("%s: code %d, output %q, err %v, %s", name, code, out, err, stderr)
	}
	return stderr
}

func TestPasswordIsAskedOnce(t *testing.T) {
	for _, keyboard := range []bool{false, true} {
		w := setup(t)
		w.web.Password.Store("s3cret %h $(x) \"'")
		w.web.Keyboard.Store(keyboard)
		a := open(t) // no Vault login at all
		add(t, a, w.personal("nas", w.web, ""), nil)
		p := &person{answers: map[string][]string{"Password for deploy@127.0.0.1 (personal/nas)": {"s3cret %h $(x) \"'"}}}
		a.ask = p.ask
		if notes := wantOK(t, a, "nas"); !strings.Contains(notes, "saved") {
			t.Errorf("no note about saving: %q", notes)
		}
		wantOK(t, open(t), "personal/nas") // nobody to ask now
		if len(p.asked) != 1 {
			t.Errorf("asked %d times: %q", len(p.asked), p.asked)
		}
	}
}

func TestWrongPasswordIsNeverSaved(t *testing.T) {
	w := setup(t)
	w.web.Password.Store("right")
	w.web.Keyboard.Store(true)
	w.web.Both.Store(true)
	a := open(t)
	s := w.personal("nas", w.web, "")
	add(t, a, s, nil)
	a.ask = (&person{answers: map[string][]string{"Password for": {"wrong1", "wrong2", "wrong3", "right"}}}).ask
	if code, _, _, err := run(t, a, "nas", "hi"); err != nil || code != 255 {
		t.Fatalf("code %d, %v", code, err)
	}
	if w.web.Tries.Load() != passwordTries {
		t.Errorf("%d tries reached the server, want %d", w.web.Tries.Load(), passwordTries)
	}
	if _, err := keychain.Get(passwordKey(s)); !errors.Is(err, keychain.ErrNotFound) {
		t.Errorf("a wrong password was saved: %v", err)
	}

	// Mistype once, then get it right.
	p := &person{answers: map[string][]string{"Password for": {"oops", "right"}}}
	a.ask = p.ask
	wantOK(t, a, "nas")
	if pw, _ := keychain.Get(passwordKey(s)); pw != "right" || len(p.asked) != 2 {
		t.Errorf("saved %q after %d questions", pw, len(p.asked))
	}

	// The server's password changes: ask again and replace the saved one.
	w.web.Password.Store("new")
	if code, _, _, err := run(t, open(t), "nas", "hi"); code == 0 && err == nil {
		t.Error("connected with an outdated password")
	}
	p = &person{answers: map[string][]string{"Password for": {"new"}}}
	a.ask = p.ask
	wantOK(t, a, "nas")
	wantOK(t, open(t), "nas")

	if err := a.Forget(s); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := run(t, open(t), "nas", "hi"); err == nil || !strings.Contains(err.Error(), "no working password is saved") {
		t.Errorf("after forget: %v", err)
	}
}

func TestPasswordThroughBastion(t *testing.T) {
	w := setup(t)
	w.web.Password.Store("inner")
	w.bastion.Password.Store("outer")
	a := open(t)
	add(t, a, w.personal("gate", w.bastion, ""), nil)
	add(t, a, w.personal("db", w.web, "gate"), nil)
	p := &person{answers: map[string][]string{"(personal/gate)": {"outer"}, "(personal/db)": {"typo", "inner"}}}
	a.ask = p.ask
	wantOK(t, a, "db")
	if len(p.asked) != 3 {
		t.Errorf("questions: %q", p.asked)
	}
	wantOK(t, open(t), "db")
	if w.bastion.Forwards.Load() == 0 {
		t.Error("the bastion was not used")
	}
}

// Without a pinned key the user must confirm the server before the password
// is asked for or sent.
func TestUnknownServerIsConfirmedFirst(t *testing.T) {
	w := setup(t)
	w.web.Password.Store("right")
	a := open(t)
	s := w.personal("nas", w.web, "")
	s.HostKey = ""
	add(t, a, s, nil)
	if _, err := keychain.Set(passwordKey(s), "right", 0); err != nil {
		t.Fatal(err)
	}
	p := &person{answers: map[string][]string{"authenticity of host": {"no"}}}
	a.ask = p.ask
	if code, _, _, err := run(t, a, "nas", "hi"); err != nil || code != 255 {
		t.Fatalf("code %d, %v", code, err)
	}
	if w.web.Tries.Load() != 0 {
		t.Error("the password was sent to an unconfirmed server")
	}
	if len(p.asked) != 1 || !strings.Contains(p.asked[0], "fingerprint") {
		t.Errorf("questions: %q", p.asked)
	}
}

func TestChangedAddressDoesNotReusePassword(t *testing.T) {
	w := setup(t)
	w.web.Password.Store("right")
	a := open(t)
	add(t, a, w.personal("nas", w.web, ""), nil)
	a.ask = (&person{answers: map[string][]string{"Password for": {"right"}}}).ask
	wantOK(t, a, "nas")
	if err := a.Edit(t.Context(), inventory.Personal, "nas", nil, func(s *inventory.Server) {
		s.Port, s.HostKey = w.bastion.Port, w.bastion.HostKey
	}); err != nil {
		t.Fatal(err)
	}
	_, _, _, err := run(t, open(t), "nas", "hi")
	if err == nil || w.bastion.Tries.Load() != 0 {
		t.Errorf("the saved password went to another server: %v", err)
	}
}

func TestStoredInVault(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	w.web.Password.Store("from-vault")
	shared := func(name, auth string, bastion string) inventory.Server {
		s := w.personal(name, w.web, bastion)
		s.Env, s.Auth = "uat", auth
		return s
	}
	add(t, a, shared("old", inventory.AuthVaultPassword, ""), &vault.Credential{Password: "from-vault"})
	wantOK(t, a, "old")
	// Password for the server, certificate for its bastion.
	add(t, a, shared("deep", inventory.AuthVaultPassword, "gateway"), &vault.Credential{Password: "from-vault"})
	wantOK(t, a, "deep")

	w.vault.creds["uat/old"] = map[string]any{"password": "outdated"}
	before := w.web.Tries.Load()
	code, _, notes, err := run(t, a, "old", "hi")
	if err != nil || code != 255 || !strings.Contains(notes, "out of date") || w.web.Tries.Load() != before+1 {
		t.Errorf("outdated: code %d, err %v, tries %d, %s", code, err, w.web.Tries.Load()-before, notes)
	}

	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(priv, "", []byte("phrase"))
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.NewSignerFromKey(priv)
	w.web.Key = signer.PublicKey()
	add(t, a, shared("keyed", inventory.AuthVaultKey, ""), &vault.Credential{PrivateKey: string(pem.EncodeToMemory(block)), Passphrase: "phrase"})
	wantOK(t, a, "keyed")

	s, err := a.Get(t.Context(), "keyed")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Remove(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	if _, ok := w.vault.creds["uat/keyed"]; ok {
		t.Error("remove left the key in Vault")
	}
}

func TestOwnKeyFile(t *testing.T) {
	w := setup(t)
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	block, err := ssh.MarshalPrivateKey(priv, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.NewSignerFromKey(priv)
	w.web.Key = signer.PublicKey()
	path := filepath.Join(t.TempDir(), "my key 100%.pem")
	if err := os.WriteFile(path, pem.EncodeToMemory(block), 0o600); err != nil {
		t.Fatal(err)
	}
	a := open(t)
	s := w.personal("ec2", w.web, "")
	s.Auth, s.KeyFile = inventory.AuthAgent, path
	add(t, a, s, nil)
	wantOK(t, a, "ec2")

	// A pane learns of the login here too, although no password is involved.
	p := &typist{Pane: pane.New(80, 24, func() {}), server: s}
	defer p.Close()
	go p.typeAt("$", "exit")
	if out, err := a.Connect(t.Context(), "ec2", sshexec.Options{Terminal: p}); err != nil || out.Code != 3 || p.logins != 1 {
		t.Errorf("code %d, %v, %d logins were reported\n%s", out.Code, err, p.logins, p.screen())
	}
}

func TestEditingSharedLists(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	s, err := a.Get(t.Context(), "gateway")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Remove(t.Context(), s); err == nil || !strings.Contains(err.Error(), "bastion of uat/inside") {
		t.Errorf("removed a bastion in use: %v", err)
	}
	if err := a.Add(t.Context(), s, nil); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Errorf("added twice: %v", err)
	}
	bad := s
	bad.Name, bad.Host = "evil", "-oProxyCommand=x"
	if err := a.Add(t.Context(), bad, nil); err == nil {
		t.Error("added an unsafe host")
	}
	// Someone else saves between our read and our write.
	err = a.Edit(t.Context(), "uat", "web", nil, func(s *inventory.Server) {
		s.Port = 2222
		w.vault.version++
	})
	if !errors.Is(err, vault.ErrConflict) {
		t.Errorf("conflict: %v", err)
	}
	bad.Env, bad.Host = "production", "h"
	if err := a.Add(t.Context(), bad, nil); err == nil || !strings.Contains(err.Error(), "may not change servers in production") {
		t.Errorf("no permission: %v", err)
	}
}

func TestPersonalWorksWithoutVault(t *testing.T) {
	w := setup(t)
	a := open(t)
	if _, err := a.Servers(t.Context(), false); err == nil || !strings.Contains(err.Error(), "zapssh add") {
		t.Errorf("empty: %v", err)
	}
	add(t, a, w.personal("nas", w.web, ""), nil)
	if l := mustList(t, a, false); len(l.Servers) != 1 || len(l.Warnings) != 0 {
		t.Errorf("%+v", l)
	}
	a = w.login(t)
	if l := mustList(t, a, false); len(l.Servers) != 7 {
		t.Errorf("%d servers", len(l.Servers))
	}
	// "web" now exists in both places, so the short name must not guess.
	add(t, a, w.personal("web", w.web, ""), nil)
	if _, _, _, err := run(t, a, "web", "hi"); err == nil || !strings.Contains(err.Error(), "more than one server: personal/web, uat/web") {
		t.Errorf("ambiguous: %v", err)
	}
	wantOK(t, a, "uat/web")
	w.vault.tokenOK.Store(false)
	if err := a.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	a = open(t)
	if l := mustList(t, a, false); len(l.Servers) != 2 || len(l.Warnings) != 1 {
		t.Errorf("logged out: %+v", l)
	}
	if _, _, _, err := run(t, a, "uat/web", "hi"); !errors.Is(err, ErrNotLoggedIn) {
		t.Errorf("shared server while logged out: %v", err)
	}
}
