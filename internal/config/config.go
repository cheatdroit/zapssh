// Package config loads and saves the local settings file. It never holds secrets.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Config holds non-secret settings.
type Config struct {
	Address   string `yaml:"address"`
	Namespace string `yaml:"namespace,omitempty"`
	Username  string `yaml:"username,omitempty"`
	AuthMount string `yaml:"auth_mount"`
	KVMount   string `yaml:"kv_mount"`
	SSHMount  string `yaml:"ssh_mount"`
	Prefix    string `yaml:"prefix"`
	// Reuse is on unless set to false.
	Reuse *bool `yaml:"reuse_connections,omitempty"`
}

// Path is the settings file location. VELOSH_CONFIG overrides it.
func Path() (string, error) {
	if p := os.Getenv("VELOSH_CONFIG"); p != "" {
		return p, nil
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("find the settings folder: %w", err)
	}
	return filepath.Join(dir, "velosh", "config.yaml"), nil
}

// Load reads the settings file, applying defaults and then VAULT_ADDR and
// VAULT_NAMESPACE. A missing file is not an error.
func Load() (Config, error) {
	c := Config{AuthMount: "userpass", KVMount: "secret", SSHMount: "ssh", Prefix: "velosh"}
	path, err := Path()
	if err != nil {
		return c, err
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return c, err
	}
	if len(bytes.TrimSpace(data)) > 0 {
		dec := yaml.NewDecoder(bytes.NewReader(data))
		dec.KnownFields(true)
		if err := dec.Decode(&c); err != nil {
			return c, fmt.Errorf("settings file %s: %w", path, err)
		}
	}
	if v := os.Getenv("VAULT_ADDR"); v != "" {
		c.Address = v
	}
	if v := os.Getenv("VAULT_NAMESPACE"); v != "" {
		c.Namespace = v
	}
	c.Address = CleanAddress(c.Address)
	return c, nil
}

// CleanAddress removes what would make two spellings of one address differ.
func CleanAddress(s string) string { return strings.TrimRight(strings.TrimSpace(s), "/") }

// Save writes the settings file so that only the current user can read it.
func (c Config) Save() error {
	path, err := Path()
	if err != nil {
		return err
	}
	data, err := yaml.Marshal(c)
	if err != nil {
		return err
	}
	return WritePrivate(path, data)
}

// WritePrivate replaces a file in one step, readable only by this user.
func WritePrivate(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".velosh-*") // mode 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// CheckAddress rejects addresses that would send the Vault password or token
// unencrypted over a network. Plain http is allowed only to this computer.
func CheckAddress(addr string) error {
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" || u.User != nil {
		return fmt.Errorf("%q is not a valid Vault address; it should look like https://vault.example.com:8200", addr)
	}
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		host := u.Hostname()
		if ip := net.ParseIP(host); host == "localhost" || (ip != nil && ip.IsLoopback()) {
			return nil
		}
		return fmt.Errorf("refusing %s: http would send your password unencrypted; use https", addr)
	}
	return fmt.Errorf("%q must start with https://", addr)
}
