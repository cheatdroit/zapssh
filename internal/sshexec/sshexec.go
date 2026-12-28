// Package sshexec prepares and runs the user's own OpenSSH client.
//
// Keys, certificates and passwords live only in this process's memory. ssh gets
// them through a private agent or helper socket. The files written for ssh
// contain no secrets.
package sshexec

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"github.com/cheatdroit/zapssh/internal/inventory"
)

// Key is a private key held in memory, with a certificate if it has one.
type Key struct {
	private any
	public  ssh.PublicKey
	cert    *ssh.Certificate
}

// NewKey creates a key pair in memory.
func NewKey() (*Key, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	sp, err := ssh.NewPublicKey(pub)
	if err != nil {
		return nil, err
	}
	return &Key{private: priv, public: sp}, nil
}

// PublicKey is the public half in authorized_keys format.
func (k *Key) PublicKey() string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(k.public)))
}

// SetCertificate attaches a signed certificate after checking it is for this key.
func (k *Key) SetCertificate(signed string) error {
	pub, _, _, _, err := ssh.ParseAuthorizedKey([]byte(signed))
	if err != nil {
		return fmt.Errorf("read certificate: %w", err)
	}
	cert, ok := pub.(*ssh.Certificate)
	if !ok || cert.CertType != ssh.UserCert {
		return errors.New("Vault did not return an SSH user certificate")
	}
	if string(cert.Key.Marshal()) != string(k.public.Marshal()) {
		return errors.New("Vault returned a certificate for a different key")
	}
	k.cert = cert
	return nil
}

// ParseKey reads a stored private key.
func ParseKey(pem, passphrase string) (*Key, error) {
	var raw any
	var err error
	if passphrase == "" {
		raw, err = ssh.ParseRawPrivateKey([]byte(pem))
	} else {
		raw, err = ssh.ParseRawPrivateKeyWithPassphrase([]byte(pem), []byte(passphrase))
	}
	if err != nil {
		return nil, err
	}
	signer, err := ssh.NewSignerFromKey(raw)
	if err != nil {
		return nil, err
	}
	return &Key{private: raw, public: signer.PublicKey()}, nil
}

// Hop is one server on the way. Key is set for certificates and stored keys.
type Hop struct {
	Server inventory.Server
	Key    *Key
}

// Options describe one connection.
type Options struct {
	Target   Hop
	Bastion  *Hop
	Command  []string // empty opens an interactive shell
	ForceTTY bool
	// Quiet makes ssh fail where it would ask something itself, such as for a
	// key's passphrase. Passwords still come from Password.
	Quiet bool

	// SharePath is a socket for sharing this connection with later sessions.
	// Empty means the connection is not shared.
	SharePath string

	Stdin          io.Reader
	Stdout, Stderr io.Writer
	// Terminal runs ssh somewhere other than in this program's own terminal.
	// The three streams are not used then.
	Terminal Terminal

	// Password supplies a server's password, at most once per server, after
	// ssh has verified the server's identity.
	Password func(inventory.Server) (string, error)
	// Ask passes any other question from ssh to the user.
	Ask func(prompt string, hide bool) (string, error)
	// Connected is called once a password login has succeeded.
	Connected func()
}

// Terminal is a place to run ssh in and to put its questions to the user.
type Terminal interface {
	Start(*exec.Cmd) error
	Wait(*exec.Cmd) error
	Ask(prompt string, hide bool) (string, error)
	CancelAsk()
	// Connected says that the login succeeded, or that it asks nothing.
	// It may be called again.
	Connected()
}

// Result says how a connection ended.
type Result struct {
	Code        int                // ssh's exit code, which is the remote command's
	Connected   bool               // meaningful only if Asked is not empty
	Asked       []inventory.Server // servers that asked for a password, in order
	Interrupted bool               // Ctrl+C
}

// Run connects and waits for the session to end.
func Run(ctx context.Context, o Options) (Result, error) {
	var res Result
	sshPath, err := FindSSH()
	if err != nil {
		return res, err
	}
	dir, err := privateDir()
	if err != nil {
		return res, err
	}
	defer os.RemoveAll(dir)

	hops := []Hop{o.Target}
	if o.Bastion != nil {
		hops = append(hops, *o.Bastion)
	}
	env := os.Environ()
	setenv := func(k, v string) { env = append(env, k+"="+v) }

	keyring := agent.NewKeyring()
	keys, passwords := 0, 0
	for _, h := range hops {
		if h.Key != nil {
			if err := keyring.Add(agent.AddedKey{PrivateKey: h.Key.private, Certificate: h.Key.cert}); err != nil {
				return res, err
			}
			keys++
		}
		if usesPassword(h.Server) {
			passwords++
		}
	}
	if keys > 0 {
		l, path, err := listen(dir, "agent")
		if err != nil {
			return res, fmt.Errorf("start the key agent: %w", err)
		}
		defer l.Close()
		go serveAgent(l, keyring)
		setenv(envAgent, path)
	}
	if userAgent := userAgent(); userAgent != "" {
		setenv(envUserAgent, userAgent)
	}
	stop := make(chan struct{}, 1)
	help := &helper{hops: hops, o: &o, stop: func() {
		select {
		case stop <- struct{}{}:
		default:
		}
	}}
	report := passwords > 0
	if o.Terminal != nil && !o.Quiet {
		if slices.ContainsFunc(hops, mayAsk) {
			report = true
		} else {
			o.Terminal.Connected()
		}
	}
	if report {
		if len(hops) == 2 && passwords == 2 && hops[0].Server.User == hops[1].Server.User &&
			promptName(hops[0].Server) == promptName(hops[1].Server) {
			return res, fmt.Errorf("%s and its bastion have the same user and address, so their password prompts can't be told apart; give both a host_key", hops[0].Server.FullName())
		}
		self, err := os.Executable()
		if err != nil {
			return res, err
		}
		l, path, err := listen(dir, "helper")
		if err != nil {
			return res, fmt.Errorf("start the password helper: %w", err)
		}
		defer l.Close()
		go help.serve(l)
		setenv(envHelper, path)
		setenv(envSelf, self)
		if passwords > 0 {
			setenv("SSH_ASKPASS", self)
			setenv("SSH_ASKPASS_REQUIRE", "force")
		}
	}

	cfgPath, err := writeConfig(dir, hops, report, o)
	if err != nil {
		return res, err
	}
	// The full path matters: ssh reuses it to start the bastion connection.
	cmd := exec.Command(sshPath, sshArgs(cfgPath, o)...)
	cmd.Env = env
	res, err = runSSH(ctx, cmd, o, stop)
	help.mu.Lock()
	defer help.mu.Unlock()
	res.Asked = help.asked
	// ssh itself fails with 255, so any other code came from the server.
	res.Connected = help.connected || res.Code != 255
	return res, err
}

// mayAsk reports whether ssh may ask something while it logs in: a password,
// whether to trust an unknown host key, or the passphrase of a key file.
func mayAsk(h Hop) bool {
	return usesPassword(h.Server) || h.Server.HostKey == "" || h.Server.Auth == inventory.AuthAgent
}

func sshArgs(cfgPath string, o Options) []string {
	args := []string{"-F", cfgPath}
	if o.ForceTTY {
		args = append(args, "-t")
	}
	args = append(args, targetAlias)
	if len(o.Command) > 0 {
		args = append(append(args, "--"), o.Command...)
	}
	return args
}

// runSSH starts ssh and waits for it. A message on stop ends it early.
func runSSH(ctx context.Context, cmd *exec.Cmd, o Options, stop <-chan struct{}) (Result, error) {
	var res Result
	start, wait := cmd.Start, cmd.Wait
	if t := o.Terminal; t != nil {
		start, wait = func() error { return t.Start(cmd) }, func() error { return t.Wait(cmd) }
	} else {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = o.Stdin, o.Stdout, o.Stderr
	}

	// Stay alive so cleanup runs. The terminal already sends Ctrl+C to ssh;
	// the other signals are passed on.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, append(forwardedSignals, os.Interrupt)...)
	defer signal.Stop(signals)
	if err := ctx.Err(); err != nil {
		return res, err
	}
	if err := start(); err != nil {
		return res, fmt.Errorf("start %s: %w", cmd.Path, err)
	}
	var interrupted, killed atomic.Bool
	ended, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case s := <-signals:
				if s == os.Interrupt {
					interrupted.Store(true)
				} else {
					_ = cmd.Process.Signal(s)
				}
			case <-stop:
				killed.Store(true)
				endProcess(cmd.Process)
			case <-ended:
				return
			}
		}
	}()

	err := wait()
	close(ended)
	<-stopped
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		err = nil
		if endedByCtrlC(ee.ProcessState) {
			interrupted.Store(true)
		}
		if res.Code = ee.ExitCode(); res.Code < 0 || killed.Load() || interrupted.Load() && endedByCtrlC(ee.ProcessState) {
			// Ended by a signal or by us. Windows reports these as ordinary
			// numbers, which would look like a remote command's exit code and
			// so like a successful login.
			res.Code = 255
		}
	}
	if res.Code == 255 && !interrupted.Load() && o.Terminal == nil {
		// ssh gets the same Ctrl+C and may end before we hear of it.
		select {
		case s := <-signals:
			interrupted.Store(s == os.Interrupt)
		case <-time.After(50 * time.Millisecond):
		}
	}
	res.Interrupted = interrupted.Load()
	return res, err
}

func serveAgent(l net.Listener, a agent.Agent) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			_ = agent.ServeAgent(a, c)
		}()
	}
}

func userAgent() string {
	if s := os.Getenv("SSH_AUTH_SOCK"); s != "" {
		return s
	}
	return defaultUserAgent
}

const (
	targetAlias  = "h0"
	bastionAlias = "h1"

	// shareSeconds is how long a connection stays open for reuse after its
	// last session closed.
	shareSeconds = "300"
)

// writeConfig writes the ssh config, and pinned host keys if there are any.
// Every value was validated by the inventory package.
func writeConfig(dir string, hops []Hop, reportLogin bool, o Options) (string, error) {
	var cfg, known strings.Builder
	knownPath := filepath.Join(dir, "known_hosts")
	for i, h := range hops {
		s := h.Server
		set := func(key, value string) { fmt.Fprintf(&cfg, "  %s %s\n", key, value) }
		fmt.Fprintf(&cfg, "Host %s\n", []string{targetAlias, bastionAlias}[i])
		set("HostName", s.Host)
		set("Port", strconv.Itoa(s.Port))
		set("User", s.User)
		if i == 0 && len(hops) == 2 {
			set("ProxyJump", bastionAlias)
		}
		if i == 0 && o.SharePath != "" {
			set("ControlMaster", "auto")
			set("ControlPath", configPath(o.SharePath))
			set("ControlPersist", shareSeconds)
			// Notice quickly when the network has gone, for example after
			// a laptop slept, so a dead connection is not offered for long.
			set("ServerAliveInterval", "10")
			set("ServerAliveCountMax", "2")
		}
		if i == 0 && reportLogin {
			set("PermitLocalCommand", "yes")
			set("LocalCommand", connectedCommand)
		}
		if o.Quiet && !usesPassword(s) {
			set("BatchMode", "yes")
		}
		switch s.Auth {
		case inventory.AuthPassword, inventory.AuthVaultPassword:
			set("PubkeyAuthentication", "no")
			set("PreferredAuthentications", "password,keyboard-interactive")
			set("NumberOfPasswordPrompts", "1")
		case inventory.AuthAgent:
			// Name the agent: ssh passes its own choice on to the bastion
			// connection, which may need a different one.
			if userAgent() == "" {
				set("IdentityAgent", "none")
			} else {
				set("IdentityAgent", "$"+envUserAgent)
			}
			if s.KeyFile != "" {
				set("IdentityFile", configPath(s.KeyFile))
				set("IdentitiesOnly", "yes")
			}
		default:
			set("IdentityAgent", "$"+envAgent)
			set("IdentityFile", "none")
			set("PreferredAuthentications", "publickey")
		}
		if s.HostKey != "" {
			fmt.Fprintf(&known, "%s %s\n", s.FullName(), s.HostKey)
			set("HostKeyAlias", s.FullName())
			set("StrictHostKeyChecking", "yes")
			set("UserKnownHostsFile", configPath(knownPath))
			set("GlobalKnownHostsFile", configPath(knownPath))
			set("UpdateHostKeys", "no")
		} else {
			set("StrictHostKeyChecking", "ask")
		}
	}
	cfg.WriteString(`Host *
  ForwardAgent no
  ControlMaster no
  ControlPath none
  ConnectTimeout 10
  ServerAliveInterval 30
`)
	if err := os.WriteFile(knownPath, []byte(known.String()), 0o600); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "config")
	return path, os.WriteFile(path, []byte(cfg.String()), 0o600)
}

// configPath quotes a path for ssh_config, where % starts a token and
// backslash may start an escape.
func configPath(p string) string {
	return `"` + strings.ReplaceAll(filepath.ToSlash(p), "%", "%%") + `"`
}

// FindSSH locates the OpenSSH client. ZAPSSH_SSH overrides it.
func FindSSH() (string, error) {
	if p := os.Getenv("ZAPSSH_SSH"); p != "" {
		return exec.LookPath(p)
	}
	if runtime.GOOS == "windows" {
		// Prefer Microsoft's build: the ssh that comes with Git cannot use
		// the Windows named pipe that the key agent listens on.
		p := filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh.exe")
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	p, err := exec.LookPath("ssh")
	if err != nil {
		return "", errors.New("the OpenSSH client was not found; install it (Linux: openssh-client; Windows: Settings > Optional features > OpenSSH Client)")
	}
	return filepath.Abs(p)
}

// Version returns the text printed by ssh -V.
func Version() (string, error) {
	p, err := FindSSH()
	if err != nil {
		return "", err
	}
	out, err := exec.Command(p, "-V").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Address formats host and port for display.
func Address(s inventory.Server) string {
	host := s.Host
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return host + ":" + strconv.Itoa(s.Port)
}
