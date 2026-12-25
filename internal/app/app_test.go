package app

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
	"golang.org/x/crypto/ssh"

	"github.com/cheatdroit/zapssh/internal/config"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/tty"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// These tests run the real ssh client against small in-process servers, so
// they also prove that the agent works with Windows OpenSSH.

var reuseInTest bool

func TestMain(m *testing.M) {
	// ssh starts this program as its password helper.
	if code, done := sshexec.HelperMain(); done {
		os.Exit(code)
	}
	os.Exit(m.Run())
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func authorizedKey(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

type sshServer struct {
	password atomic.Value // string; set to accept password logins
	keyboard atomic.Bool  // ask for it with keyboard-interactive instead
	both     atomic.Bool  // or offer both ways, like many real servers
	key      ssh.PublicKey
	tries    atomic.Int32
	logins   atomic.Int32

	port     int
	hostKey  string
	sessions atomic.Int32
	forwards atomic.Int32
}

// startSSH accepts certificates from ca that name principal.
func startSSH(t *testing.T, ca ssh.PublicKey, principal string) *sshServer {
	t.Helper()
	host := newSigner(t)
	srv := &sshServer{hostKey: authorizedKey(host.PublicKey())}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if srv.key != nil && bytes.Equal(key.Marshal(), srv.key.Marshal()) {
			return &ssh.Permissions{Extensions: map[string]string{"permit-port-forwarding": ""}}, nil
		}
		cert, ok := key.(*ssh.Certificate)
		if !ok || !bytes.Equal(cert.SignatureKey.Marshal(), ca.Marshal()) {
			return nil, errors.New("not a certificate from the trusted CA")
		}
		if err := (&ssh.CertChecker{}).CheckCert(principal, cert); err != nil {
			return nil, err
		}
		return &cert.Permissions, nil
	}}
	check := func(pw string) (*ssh.Permissions, error) {
		srv.tries.Add(1)
		if want, _ := srv.password.Load().(string); want == "" || pw != want {
			return nil, errors.New("wrong password")
		}
		return &ssh.Permissions{Extensions: map[string]string{"permit-port-forwarding": ""}}, nil
	}
	byPassword := func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) { return check(string(pw)) }
	byKeyboard := func(_ ssh.ConnMetadata, ask ssh.KeyboardInteractiveChallenge) (*ssh.Permissions, error) {
		a, err := ask("", "", []string{"Password: "}, []bool{false})
		if err != nil || len(a) != 1 {
			return nil, errors.New("no answer")
		}
		return check(a[0])
	}
	cfg.AddHostKey(host)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	srv.port = l.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			offer := *cfg
			if !srv.keyboard.Load() || srv.both.Load() {
				offer.PasswordCallback = byPassword
			}
			if srv.keyboard.Load() {
				offer.KeyboardInteractiveCallback = byKeyboard
			}
			go srv.serve(c, &offer)
		}
	}()
	return srv
}

// shell repeats what is typed until a line says exit, which ends it with 3.
func shell(ch ssh.Channel) {
	defer ch.Close()
	fmt.Fprint(ch, "$ ")
	var line []byte
	for b := make([]byte, 1); ; {
		if _, err := ch.Read(b); err != nil {
			return
		}
		if b[0] != '\r' {
			line = append(line, b[0])
			_, _ = ch.Write(b)
			continue
		}
		if string(line) == "exit" {
			fmt.Fprint(ch, "\r\nlogout\r\n")
			_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{3}))
			return
		}
		fmt.Fprintf(ch, "\r\nran: %s\r\n$ ", line)
		line = nil
	}
}

func (srv *sshServer) serve(c net.Conn, cfg *ssh.ServerConfig) {
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	defer conn.Close()
	srv.logins.Add(1)
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		switch nc.ChannelType() {
		case "session":
			ch, creqs, err := nc.Accept()
			if err != nil {
				return
			}
			go func() {
				for r := range creqs {
					if r.Type == "pty-req" || r.Type == "window-change" {
						r.Reply(true, nil)
						continue
					}
					if r.Type == "shell" {
						srv.sessions.Add(1)
						r.Reply(true, nil)
						go shell(ch)
						continue
					}
					if r.Type != "exec" {
						r.Reply(false, nil)
						continue
					}
					srv.sessions.Add(1)
					r.Reply(true, nil)
					var p struct{ Command string }
					_ = ssh.Unmarshal(r.Payload, &p)
					fmt.Fprint(ch, "ran: "+p.Command)
					var code uint32
					if n, err := strconv.Atoi(strings.TrimPrefix(p.Command, "exit ")); err == nil {
						code = uint32(n)
					}
					ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Code uint32 }{code}))
					ch.Close()
				}
			}()
		case "direct-tcpip":
			if _, ok := conn.Permissions.Extensions["permit-port-forwarding"]; !ok {
				nc.Reject(ssh.Prohibited, "forwarding not permitted")
				continue
			}
			var p struct {
				Host   string
				Port   uint32
				Origin string
				OPort  uint32
			}
			_ = ssh.Unmarshal(nc.ExtraData(), &p)
			out, err := net.Dial("tcp", net.JoinHostPort(p.Host, strconv.Itoa(int(p.Port))))
			if err != nil {
				nc.Reject(ssh.ConnectionFailed, err.Error())
				continue
			}
			srv.forwards.Add(1)
			ch, creqs, err := nc.Accept()
			if err != nil {
				return
			}
			go ssh.DiscardRequests(creqs)
			go func() { io.Copy(ch, out); ch.Close() }()
			go func() { io.Copy(out, ch); out.Close() }()
		default:
			nc.Reject(ssh.UnknownChannelType, "")
		}
	}
}

type fakeVault struct {
	ca        ssh.Signer
	inventory map[string]any // by environment; nil means access refused
	creds     map[string]any // by environment/name
	version   int            // of every server list
	extension map[string]string
	tokenOK   atomic.Bool
	ttl       int

	requests atomic.Int32
	hook     func(path string) // runs before an authorised request is answered
}

func (v *fakeVault) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	reply := func(code int, body any) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(body)
	}
	deny := func(code int, msg string) { reply(code, map[string]any{"errors": []string{msg}}) }
	path := strings.TrimPrefix(r.URL.Path, "/v1/")
	var body map[string]any
	_ = json.NewDecoder(r.Body).Decode(&body)

	if path == "auth/userpass/login/asha" {
		if body["password"] != "right" {
			deny(400, "invalid username or password")
			return
		}
		v.tokenOK.Store(true)
		reply(200, map[string]any{"auth": map[string]any{"client_token": "tok", "lease_duration": v.ttl}})
		return
	}
	if r.Header.Get("X-Vault-Token") != "tok" || !v.tokenOK.Load() {
		deny(403, "permission denied")
		return
	}
	v.requests.Add(1)
	if v.hook != nil {
		v.hook(path)
	}
	switch {
	case path == "auth/token/lookup-self":
		reply(200, map[string]any{"data": map[string]any{}})
	case path == "auth/token/revoke-self":
		v.tokenOK.Store(false)
		w.WriteHeader(204)
	case strings.TrimSuffix(path, "/") == "secret/metadata/zapssh/inventory":
		keys := []string{}
		for k := range v.inventory {
			keys = append(keys, k)
		}
		reply(200, map[string]any{"data": map[string]any{"keys": keys}})
	case strings.HasPrefix(path, "secret/data/zapssh/inventory/"):
		inv, ok := v.inventory[strings.TrimPrefix(path, "secret/data/zapssh/inventory/")]
		if !ok || inv == nil {
			deny(403, "permission denied")
			return
		}
		if r.Method != http.MethodGet {
			if cas := body["options"].(map[string]any)["cas"]; cas != float64(v.version) {
				deny(400, "check-and-set parameter did not match the current version")
				return
			}
			v.version++
			v.inventory[strings.TrimPrefix(path, "secret/data/zapssh/inventory/")] = body["data"]
			reply(200, map[string]any{})
			return
		}
		reply(200, map[string]any{"data": map[string]any{"data": inv, "metadata": map[string]any{"version": v.version}}})
	case strings.HasPrefix(path, "secret/data/zapssh/credentials/"):
		name := strings.TrimPrefix(path, "secret/data/zapssh/credentials/")
		switch r.Method {
		case http.MethodGet:
			if c, ok := v.creds[name]; ok {
				reply(200, map[string]any{"data": map[string]any{"data": c}})
			} else {
				deny(404, "")
			}
		case http.MethodDelete:
			delete(v.creds, name)
			w.WriteHeader(204)
		default:
			v.creds[name] = body["data"]
			reply(200, map[string]any{})
		}
	case strings.HasPrefix(path, "ssh/sign/"):
		ext, ok := v.extension[strings.TrimPrefix(path, "ssh/sign/")]
		if !ok {
			deny(403, "permission denied")
			return
		}
		pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(body["public_key"].(string)))
		if err != nil {
			deny(400, err.Error())
			return
		}
		cert := &ssh.Certificate{
			Key: pub, CertType: ssh.UserCert, KeyId: "test",
			ValidPrincipals: []string{body["valid_principals"].(string)},
			ValidAfter:      uint64(time.Now().Add(-time.Minute).Unix()),
			ValidBefore:     uint64(time.Now().Add(2 * time.Minute).Unix()),
			Permissions:     ssh.Permissions{Extensions: map[string]string{ext: ""}},
		}
		if err := cert.SignCert(rand.Reader, v.ca); err != nil {
			deny(500, err.Error())
			return
		}
		reply(200, map[string]any{"data": map[string]any{"signed_key": string(ssh.MarshalAuthorizedKey(cert))}})
	default:
		deny(404, "")
	}
}

type world struct {
	stop         func()
	vault        *fakeVault
	web, bastion *sshServer
	cfg          config.Config
}

func setup(t *testing.T) *world {
	t.Helper()
	keyring.MockInit()
	for _, v := range []string{"VAULT_ADDR", "VAULT_TOKEN", "VAULT_NAMESPACE"} {
		t.Setenv(v, "")
	}
	t.Setenv("ZAPSSH_CONFIG", filepath.Join(t.TempDir(), "sub", "config.yaml"))
	cache := t.TempDir()
	t.Setenv("XDG_CACHE_HOME", cache) // Linux
	t.Setenv("LocalAppData", cache)   // Windows
	ca := newSigner(t)
	w := &world{
		web:     startSSH(t, ca.PublicKey(), "uat-deploy"),
		bastion: startSSH(t, ca.PublicKey(), "uat-bastion"),
	}
	server := func(s *sshServer, principal string, extra map[string]any) map[string]any {
		m := map[string]any{"host": "127.0.0.1", "port": s.port, "user": "deploy",
			"auth": "certificate", "principal": principal, "host_key": s.hostKey}
		for k, v := range extra {
			m[k] = v
		}
		return m
	}
	w.vault = &fakeVault{ca: ca, ttl: 32 * 3600, version: 3, creds: map[string]any{},
		extension: map[string]string{"uat": "permit-pty", "uat-bastion": "permit-port-forwarding"},
		inventory: map[string]any{
			"production": nil,
			"uat": map[string]any{"version": 1, "servers": map[string]any{
				"web":     server(w.web, "uat-deploy", nil),
				"inside":  server(w.web, "uat-deploy", map[string]any{"bastion": "gateway"}),
				"gateway": server(w.bastion, "uat-bastion", map[string]any{"role": "uat-bastion"}),
				"wrong":   server(w.web, "someone-else", nil),
				"badkey":  server(w.web, "uat-deploy", map[string]any{"host_key": w.bastion.hostKey}),
				"norole":  server(w.web, "uat-deploy", map[string]any{"role": "production"}),
			}},
		}}
	hs := httptest.NewServer(w.vault)
	t.Cleanup(hs.Close)
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	cfg.Address, cfg.Username = hs.URL, "asha"
	// Most tests are about a full login; reuse has its own.
	off := false
	cfg.Reuse = &off
	t.Setenv("XDG_RUNTIME_DIR", "")
	w.stop = hs.Close
	w.cfg = cfg
	return w
}

func (w *world) login(t *testing.T) *App {
	t.Helper()
	if _, err := Login(t.Context(), w.cfg, "right"); err != nil {
		t.Fatal(err)
	}
	return open(t)
}

// open acts like a new command. Nobody is at the terminal unless a test says so.
func open(t *testing.T) *App {
	t.Helper()
	a, err := Open()
	if err != nil {
		t.Fatal(err)
	}
	if a.Config.Reuse == nil && !reuseInTest {
		off := false
		a.Config.Reuse = &off
	}
	a.ask = func(string, bool) (string, error) { return "", tty.ErrNoTerminal }
	return a
}

func run(t *testing.T, a *App, server string, command ...string) (code int, stdout, stderr string, err error) {
	t.Helper()
	if _, err := sshexec.FindSSH(); err != nil {
		t.Fatalf("these tests need OpenSSH: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	res, err := a.Connect(ctx, server, sshexec.Options{Command: command, Stdout: &out, Stderr: &errOut})
	return res.Code, out.String(), errOut.String() + strings.Join(res.Notes, "\n"), err
}

func TestConnect(t *testing.T) {
	a := setup(t).login(t)
	for _, name := range []string{"uat/web", "web"} {
		code, out, stderr, err := run(t, a, name, "hello", "world")
		if err != nil || code != 0 || out != "ran: hello world" {
			t.Errorf("%s: code %d, output %q, err %v, stderr %s", name, code, out, err, stderr)
		}
	}
	if code, _, stderr, err := run(t, a, "web", "exit 7"); err != nil || code != 7 {
		t.Errorf("exit code: got %d, %v, %s", code, err, stderr)
	}
}

func TestConnectThroughBastion(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	code, out, stderr, err := run(t, a, "inside", "hello")
	if err != nil || code != 0 || out != "ran: hello" {
		t.Fatalf("code %d, output %q, err %v, stderr %s", code, out, err, stderr)
	}
	if w.bastion.forwards.Load() != 1 || w.bastion.sessions.Load() != 0 {
		t.Errorf("bastion: %d forwards, %d sessions; want 1 and 0", w.bastion.forwards.Load(), w.bastion.sessions.Load())
	}
}

func TestRefusals(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	if code, _, stderr, err := run(t, a, "wrong", "x"); err != nil || code != 255 || !strings.Contains(stderr, "Permission denied") {
		t.Errorf("wrong principal: code %d, err %v, stderr %s", code, err, stderr)
	}
	if code, _, stderr, err := run(t, a, "badkey", "x"); err != nil || code != 255 || !strings.Contains(stderr, "Host key verification failed") {
		t.Errorf("changed host key: code %d, err %v, stderr %s", code, err, stderr)
	}
	if w.web.sessions.Load() != 0 {
		t.Error("a refused connection still ran a command")
	}
	for name, want := range map[string]string{
		"norole":         "isn't allowed to connect to uat/norole",
		"production/web": "isn't allowed to use production",
		"missing":        "no such server: missing",
		"uat/-oFoo":      "not a valid server name",
	} {
		if _, _, _, err := run(t, a, name, "x"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got error %v, want %q", name, err, want)
		}
	}
}

func TestList(t *testing.T) {
	w := setup(t)
	a := w.login(t)
	w.vault.inventory["broken"] = map[string]any{"version": 1, "servers": map[string]any{
		"x": map[string]any{"host": "h", "user": "u", "auth": "certificate", "principal": "p", "ProxyCommand": "evil"}}}
	for range 2 { // the warning must not disappear the second time
		l, err := a.Servers(t.Context(), false)
		if err != nil || len(l.Servers) != 6 {
			t.Fatalf("got %d servers, %v", len(l.Servers), err)
		}
		if len(l.Warnings) != 1 || !strings.Contains(l.Warnings[0].Error(), "ProxyCommand") {
			t.Errorf("warnings: %v", l.Warnings)
		}
	}
}

func TestLogin(t *testing.T) {
	w := setup(t)
	if err := open(t).LoginErr; !errors.Is(err, ErrNotLoggedIn) {
		t.Errorf("before login: %v", err)
	}
	if _, err := Login(t.Context(), w.cfg, "wrong"); !errors.Is(err, vault.ErrBadLogin) {
		t.Errorf("wrong password: %v", err)
	}
	a := w.login(t)
	// The server offered 32 hours; zapssh must still stop at 8.
	if d := time.Until(a.Session.Expires); d > vault.MaxSession || d < vault.MaxSession-time.Minute {
		t.Errorf("session lasts %v", d)
	}
	w.vault.tokenOK.Store(false) // revoked by an administrator
	if _, _, _, err := run(t, a, "web", "x"); !errors.Is(err, ErrExpired) {
		t.Errorf("revoked token: %v", err)
	}
	w.vault.tokenOK.Store(true)
	if err := a.Logout(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.vault.tokenOK.Load() {
		t.Error("logout did not revoke the token")
	}
	if err := open(t).LoginErr; !errors.Is(err, ErrNotLoggedIn) {
		t.Errorf("after logout: %v", err)
	}
}

func TestExpiredSession(t *testing.T) {
	w := setup(t)
	w.vault.ttl = 1
	w.login(t)
	time.Sleep(1100 * time.Millisecond)
	if err := open(t).LoginErr; !errors.Is(err, ErrExpired) {
		t.Errorf("got %v", err)
	}
}
