package app

import (
	"context"
	"errors"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// Entry is what a person fills in about a server in a window.
type Entry struct {
	Env, Name string
	Host      string
	Port      int
	User      string
	Auth      string
	Principal string // for certificates
	KeyFile   string // for personal servers with the user's own key
	Bastion   string

	// New logins to keep in Vault. Empty ones leave the current login alone.
	Password, ImportKey, Passphrase string
}

// apply copies the entry into s, leaving what it does not mention alone.
func (e Entry) apply(s *inventory.Server) {
	s.SetAuth(e.Auth)
	s.Host, s.Port, s.User, s.Bastion = e.Host, e.Port, e.User, e.Bastion
	switch {
	case s.Auth == inventory.AuthCertificate:
		s.Principal = e.Principal
	case s.Auth == inventory.AuthAgent && s.Env == inventory.Personal:
		s.KeyFile = e.KeyFile
	}
}

// Store is where SaveEntry puts servers.
type Store interface {
	Add(ctx context.Context, s inventory.Server, cred *vault.Credential) error
	Edit(ctx context.Context, env, name string, cred *vault.Credential, update func(*inventory.Server)) error
}

// SaveEntry adds a server, or changes old if that has a name.
func SaveEntry(ctx context.Context, st Store, old inventory.Server, e Entry) (inventory.Server, error) {
	editing := old.Name != ""
	s := old
	if !editing {
		s.Env, s.Name = e.Env, e.Name
	}
	if err := inventory.CheckName(s.Env, s.Name); err != nil {
		return s, err
	}
	if e.Host == "" || e.User == "" {
		return s, errors.New("host and user are needed")
	}
	e.apply(&s)
	var err error
	if s.KeyFile, err = KeyFilePath(s.KeyFile); err != nil {
		return s, err
	}
	e.KeyFile = s.KeyFile
	cred, err := NewCredential(s, CredentialInput{
		Password:   func() (string, error) { return e.Password, nil },
		KeyFile:    e.ImportKey,
		Passphrase: func() (string, error) { return e.Passphrase, nil },
	}, !editing || s.Auth != old.Auth || s.Auth == inventory.AuthVaultPassword && e.Password != "")
	if err != nil {
		return s, err
	}
	if !editing {
		return s, st.Add(ctx, s, cred)
	}
	return s, st.Edit(ctx, s.Env, s.Name, cred, e.apply)
}
