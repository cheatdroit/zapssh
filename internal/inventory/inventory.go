// Package inventory defines server entries and validates them.
//
// Entries come from a shared list, so they are treated as untrusted: a bad
// value must never be able to add an option to an ssh config file.
package inventory

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"regexp"
	"slices"
	"sort"
	"strings"

	"golang.org/x/crypto/ssh"
)

// Login methods.
const (
	AuthCertificate   = "certificate"    // short-lived certificate signed by Vault
	AuthVaultPassword = "vault-password" // password kept in Vault
	AuthVaultKey      = "vault-key"      // private key kept in Vault
	AuthPassword      = "password"       // typed once, then in the OS keychain
	AuthAgent         = "agent"          // the user's own SSH keys or agent
)

// Personal is the environment of servers kept only on this computer.
const Personal = "personal"

// Logins lists the methods an environment may use, its default first.
// Shared servers may not use "password": their secrets belong in Vault.
func Logins(env string) []string {
	if env == Personal {
		return []string{AuthPassword, AuthAgent}
	}
	return []string{AuthCertificate, AuthVaultPassword, AuthVaultKey, AuthAgent}
}

// Server is one entry. Env and Name are filled in from where it was found.
type Server struct {
	Env  string `json:"-"`
	Name string `json:"-"`

	Host      string `json:"host"`
	Port      int    `json:"port,omitempty"`
	User      string `json:"user"`
	Auth      string `json:"auth"`
	Principal string `json:"principal,omitempty"`
	Role      string `json:"role,omitempty"`
	Bastion   string `json:"bastion,omitempty"`
	HostKey   string `json:"host_key,omitempty"`
	KeyFile   string `json:"key_file,omitempty"` // personal servers only
}

// FullName is environment/name.
func (s Server) FullName() string { return s.Env + "/" + s.Name }

type document struct {
	Version int               `json:"version"`
	Servers map[string]Server `json:"servers"`
}

var (
	nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,62}$`)
	hostRE = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	userRE = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$`)
)

// ValidName reports whether s can be an environment, server or role name.
func ValidName(s string) bool { return nameRE.MatchString(s) }

// CheckName explains what is wrong with a new server's name, if anything.
func CheckName(env, name string) error {
	const rule = "use letters, digits, dots, dashes and underscores, starting with a letter or digit"
	if !ValidName(name) {
		return fmt.Errorf("%q is not a valid server name; %s", name, rule)
	}
	if !ValidName(env) {
		return fmt.Errorf("%q is not a valid environment name; %s", env, rule)
	}
	return nil
}

// SetAuth changes the login method and clears what belonged to the old one.
func (s *Server) SetAuth(auth string) {
	if s.Auth != auth {
		s.Auth, s.Role, s.Principal, s.KeyFile = auth, "", "", ""
	}
}

// Parse reads one environment's list. Unknown fields are refused.
func Parse(env string, data []byte) (map[string]Server, error) {
	if !ValidName(env) {
		return nil, fmt.Errorf("invalid environment name %q", env)
	}
	var doc document
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("server list for %s: %w", env, err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("server list for %s: unexpected data at the end", env)
	}
	if doc.Version != 1 {
		return nil, fmt.Errorf("server list for %s has version %d; this zapssh understands version 1", env, doc.Version)
	}
	out := make(map[string]Server, len(doc.Servers))
	for name, s := range doc.Servers {
		s.Env, s.Name = env, name
		if s.Port == 0 {
			s.Port = 22
		}
		if s.Role == "" && s.Auth == AuthCertificate {
			s.Role = env
		}
		if err := s.validate(); err != nil {
			return nil, fmt.Errorf("server %q in %s: %w", name, env, err)
		}
		out[name] = s
	}
	for _, s := range out {
		if s.Bastion == "" {
			continue
		}
		b, ok := out[s.Bastion]
		if !ok {
			return nil, fmt.Errorf("server %s: bastion %q is not in the same environment", s.FullName(), s.Bastion)
		}
		if b.Bastion != "" {
			return nil, fmt.Errorf("server %s: its bastion %s has a bastion too; only one is supported", s.FullName(), b.FullName())
		}
	}
	return out, nil
}

func (s *Server) validate() error {
	if !ValidName(s.Name) {
		return errors.New("invalid name")
	}
	if net.ParseIP(s.Host) == nil && !hostRE.MatchString(s.Host) {
		return fmt.Errorf("invalid host %q", s.Host)
	}
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("invalid port %d", s.Port)
	}
	if !userRE.MatchString(s.User) {
		return fmt.Errorf("invalid user %q", s.User)
	}
	if !slices.Contains(Logins(s.Env), s.Auth) {
		return fmt.Errorf("login method %q can't be used here; choose from: %s", s.Auth, strings.Join(Logins(s.Env), ", "))
	}
	if s.Auth == AuthCertificate {
		if !ValidName(s.Role) {
			return fmt.Errorf("invalid role %q", s.Role)
		}
		if !ValidName(s.Principal) {
			return fmt.Errorf("invalid or missing principal %q", s.Principal)
		}
	} else if s.Role != "" || s.Principal != "" {
		return fmt.Errorf("role and principal are only for the %s login method", AuthCertificate)
	}
	if s.KeyFile != "" {
		if s.Env != Personal || s.Auth != AuthAgent {
			return fmt.Errorf("a key file is only for personal servers with the %s login method", AuthAgent)
		}
		if strings.ContainsFunc(s.KeyFile, func(r rune) bool { return r < ' ' || r == '"' || r == 0x7f }) {
			return errors.New("invalid key file path")
		}
	}
	if s.HostKey != "" {
		key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(s.HostKey))
		if err != nil || len(options) > 0 || len(bytes.TrimSpace(rest)) > 0 {
			return errors.New("host_key is not a single SSH public key")
		}
		// Store it re-encoded so no comment or stray text survives.
		s.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	}
	return nil
}

// Encode writes a list in the form Parse reads.
func Encode(servers map[string]Server) ([]byte, error) {
	return json.Marshal(document{Version: 1, Servers: servers})
}

// Sort orders servers by environment, then name.
func Sort(list []Server) {
	sort.Slice(list, func(i, j int) bool {
		if list[i].Env != list[j].Env {
			return list[i].Env < list[j].Env
		}
		return list[i].Name < list[j].Name
	})
}
