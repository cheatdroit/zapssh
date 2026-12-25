package app

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/crypto/ssh"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// ErrNeedKeyFile means a login method needs a private key file to store.
var ErrNeedKeyFile = errors.New("this login method needs a private key file")

// CredentialInput is where a new stored login comes from. The functions are
// called only if their answer is needed.
type CredentialInput struct {
	Password   func() (string, error)
	KeyFile    string
	Passphrase func() (string, error)
}

// NewCredential builds what s's login method keeps in Vault. It returns nil if
// there is nothing to store: either the method stores nothing, or required is
// false and no new key file was given.
func NewCredential(s inventory.Server, in CredentialInput, required bool) (*vault.Credential, error) {
	switch s.Auth {
	case inventory.AuthVaultPassword:
		if !required {
			return nil, nil
		}
		pw, err := in.Password()
		if err != nil {
			return nil, err
		}
		if pw == "" {
			return nil, errors.New("enter the server's password")
		}
		return &vault.Credential{Password: pw}, nil
	case inventory.AuthVaultKey:
		if in.KeyFile != "" {
			return keyCredential(in.KeyFile, in.Passphrase)
		}
		if required {
			return nil, ErrNeedKeyFile
		}
	}
	return nil, nil
}

// KeyFilePath turns what a user typed into a full path to an existing file.
func KeyFilePath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if rest, ok := strings.CutPrefix(filepath.ToSlash(p), "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, rest)
	}
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("key file: %w", err)
	}
	return p, nil
}

// keyCredential reads a private key file. passphrase is called only if the key
// needs one.
func keyCredential(path string, passphrase func() (string, error)) (*vault.Credential, error) {
	path, err := KeyFilePath(path)
	if err != nil {
		return nil, err
	}
	pem, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	cred := vault.Credential{PrivateKey: string(pem)}
	_, err = ssh.ParseRawPrivateKey(pem)
	var locked *ssh.PassphraseMissingError
	if errors.As(err, &locked) {
		if cred.Passphrase, err = passphrase(); err != nil {
			return nil, err
		}
		if cred.Passphrase == "" {
			return nil, errors.New("this private key needs its passphrase")
		}
		_, err = ssh.ParseRawPrivateKeyWithPassphrase(pem, []byte(cred.Passphrase))
	}
	if err != nil {
		return nil, fmt.Errorf("%s is not a usable private key: %w", path, err)
	}
	return &cred, nil
}
