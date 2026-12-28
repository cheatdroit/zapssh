// Package sshtest has a small SSH server for tests.
package sshtest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

// NewSigner makes a new key.
func NewSigner(t testing.TB) ssh.Signer {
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

// AuthorizedKey writes a key the way servers and zapssh do.
func AuthorizedKey(k ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k)))
}

// Server accepts logins, runs a pretend shell and commands, and forwards ports.
type Server struct {
	Password atomic.Value // string; set to accept password logins
	Keyboard atomic.Bool  // ask for it with keyboard-interactive instead
	Both     atomic.Bool  // or offer both ways, like many real servers
	Key      ssh.PublicKey
	Report   atomic.Value // string; printed by "exec sh -s", which then waits
	Tries    atomic.Int32
	Logins   atomic.Int32

	Port     int
	HostKey  string
	Sessions atomic.Int32
	Forwards atomic.Int32

	lines chan string // typed in shells
}

// Await waits until someone has typed line in a shell of the server.
func (srv *Server) Await(t testing.TB, line string) {
	t.Helper()
	late := time.After(15 * time.Second)
	for {
		select {
		case got := <-srv.lines:
			if got == line {
				return
			}
		case <-late:
			t.Fatalf("%q did not reach the server", line)
		}
	}
}

// Start accepts certificates from ca that name principal. ca may be nil.
func Start(t testing.TB, ca ssh.PublicKey, principal string) *Server {
	t.Helper()
	host := NewSigner(t)
	srv := &Server{lines: make(chan string, 100), HostKey: AuthorizedKey(host.PublicKey())}
	cfg := &ssh.ServerConfig{PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
		if srv.Key != nil && bytes.Equal(key.Marshal(), srv.Key.Marshal()) {
			return &ssh.Permissions{Extensions: map[string]string{"permit-port-forwarding": ""}}, nil
		}
		cert, ok := key.(*ssh.Certificate)
		if !ok || ca == nil || !bytes.Equal(cert.SignatureKey.Marshal(), ca.Marshal()) {
			return nil, errors.New("not a certificate from the trusted CA")
		}
		if err := (&ssh.CertChecker{}).CheckCert(principal, cert); err != nil {
			return nil, err
		}
		return &cert.Permissions, nil
	}}
	check := func(pw string) (*ssh.Permissions, error) {
		srv.Tries.Add(1)
		if want, _ := srv.Password.Load().(string); want == "" || pw != want {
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
	srv.Port = l.Addr().(*net.TCPAddr).Port
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			offer := *cfg
			if !srv.Keyboard.Load() || srv.Both.Load() {
				offer.PasswordCallback = byPassword
			}
			if srv.Keyboard.Load() {
				offer.KeyboardInteractiveCallback = byKeyboard
			}
			go srv.serve(c, &offer)
		}
	}()
	return srv
}

// shell repeats what is typed until a line says exit, which ends it with 3.
func (srv *Server) shell(ch ssh.Channel) {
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
		select {
		case srv.lines <- string(line):
		default: // nobody is interested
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

func (srv *Server) serve(c net.Conn, cfg *ssh.ServerConfig) {
	conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		c.Close()
		return
	}
	defer conn.Close()
	srv.Logins.Add(1)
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
						srv.Sessions.Add(1)
						r.Reply(true, nil)
						go srv.shell(ch)
						continue
					}
					if r.Type != "exec" {
						r.Reply(false, nil)
						continue
					}
					srv.Sessions.Add(1)
					r.Reply(true, nil)
					var p struct{ Command string }
					_ = ssh.Unmarshal(r.Payload, &p)
					if report, _ := srv.Report.Load().(string); report != "" && p.Command == "exec sh -s" {
						fmt.Fprint(ch, report)
						continue
					}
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
			srv.Forwards.Add(1)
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
