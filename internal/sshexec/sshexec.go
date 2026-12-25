// Package sshexec prepares and runs the user's own OpenSSH client.
//
// Keys and certificates live only in this process's memory and are offered to
// ssh through a private agent. The files written for ssh contain no secrets.
package sshexec

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"

	"velosh/internal/inventory"
)

// Key is a single-use key pair and, once added, its certificate.
type Key struct {
	private ed25519.PrivateKey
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

// Options describe one connection.
type Options struct {
	Target   inventory.Server
	Bastion  *inventory.Server
	Keys     []*Key
	Command  []string // empty opens an interactive shell
	ForceTTY bool

	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Run connects and returns ssh's exit code, which is the remote command's.
func Run(ctx context.Context, o Options) (int, error) {
	sshPath, err := FindSSH()
	if err != nil {
		return 0, err
	}
	dir, err := privateDir()
	if err != nil {
		return 0, err
	}
	defer os.RemoveAll(dir)

	keyring := agent.NewKeyring()
	for _, k := range o.Keys {
		if k.cert == nil {
			return 0, errors.New("internal error: key has no certificate")
		}
		if err := keyring.Add(agent.AddedKey{PrivateKey: k.private, Certificate: k.cert}); err != nil {
			return 0, err
		}
	}
	socket, stop, err := serveAgent(keyring, dir)
	if err != nil {
		return 0, fmt.Errorf("start the key agent: %w", err)
	}
	defer stop()

	cfgPath, err := writeConfig(dir, o)
	if err != nil {
		return 0, err
	}
	args := []string{"-F", cfgPath}
	if o.ForceTTY {
		args = append(args, "-t")
	}
	args = append(args, targetAlias)
	if len(o.Command) > 0 {
		args = append(append(args, "--"), o.Command...)
	}

	// The full path matters: ssh reuses it to start the bastion connection.
	cmd := exec.Command(sshPath, args...)
	cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK="+socket)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = o.Stdin, o.Stdout, o.Stderr

	// Stay alive so cleanup runs. The terminal already sends Ctrl+C to ssh;
	// the other signals are passed on.
	signals := make(chan os.Signal, 4)
	signal.Notify(signals, append(forwardedSignals, os.Interrupt)...)
	defer signal.Stop(signals)
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", sshPath, err)
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case s := <-signals:
				if s != os.Interrupt {
					_ = cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()

	err = cmd.Wait()
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if code := ee.ExitCode(); code >= 0 {
			return code, nil
		}
		return 255, nil // ssh was killed by a signal
	}
	return 0, err
}

const (
	targetAlias  = "h0"
	bastionAlias = "h1"
)

// writeConfig writes the ssh config, and pinned host keys if there are any.
// Every value was validated by the inventory package.
func writeConfig(dir string, o Options) (string, error) {
	type hop struct {
		alias  string
		server inventory.Server
	}
	hops := []hop{{targetAlias, o.Target}}
	if o.Bastion != nil {
		hops = append(hops, hop{bastionAlias, *o.Bastion})
	}
	var cfg, known strings.Builder
	knownPath := filepath.Join(dir, "known_hosts")
	for _, h := range hops {
		s := h.server
		fmt.Fprintf(&cfg, "Host %s\n  HostName %s\n  Port %d\n  User %s\n", h.alias, s.Host, s.Port, s.User)
		if h.alias == targetAlias && o.Bastion != nil {
			fmt.Fprintf(&cfg, "  ProxyJump %s\n", bastionAlias)
		}
		if s.HostKey != "" {
			fmt.Fprintf(&known, "%s %s\n", s.FullName(), s.HostKey)
			fmt.Fprintf(&cfg, "  HostKeyAlias %s\n  StrictHostKeyChecking yes\n  UserKnownHostsFile %s\n  GlobalKnownHostsFile %s\n  UpdateHostKeys no\n",
				s.FullName(), configPath(knownPath), configPath(knownPath))
		} else {
			cfg.WriteString("  StrictHostKeyChecking ask\n")
		}
	}
	cfg.WriteString(`Host *
  IdentityAgent SSH_AUTH_SOCK
  IdentityFile none
  PreferredAuthentications publickey
  PasswordAuthentication no
  KbdInteractiveAuthentication no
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

// FindSSH locates the OpenSSH client. VELOSH_SSH overrides it.
func FindSSH() (string, error) {
	if p := os.Getenv("VELOSH_SSH"); p != "" {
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
