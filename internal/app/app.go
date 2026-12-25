// Package app holds everything the command line and the TUI share.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/cheatdroit/zapssh/internal/config"
	"github.com/cheatdroit/zapssh/internal/keychain"
	"github.com/cheatdroit/zapssh/internal/tty"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// Errors shown to the user as they are.
var (
	ErrNotLoggedIn = errors.New("you are not logged in; run: zapssh login")
	ErrExpired     = errors.New("your login expired; run: zapssh login")
)

// App is one invocation's state.
type App struct {
	Config   config.Config
	Session  vault.Session
	LoginErr error // why Vault can't be used; personal servers still work

	vault *vault.Client
	copy  listCopy // empty when VAULT_TOKEN is used

	// ask puts a question to the user at the terminal.
	ask func(prompt string, hide bool) (string, error)
}

func sessionKey(c config.Config) string { return "session|" + c.Address + "|" + c.Namespace }

// Open loads the settings and the saved login. It makes no network request.
func Open() (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	a := &App{Config: cfg, ask: tty.Ask}
	a.LoginErr = a.openVault()
	return a, nil
}

func (a *App) openVault() (err error) {
	cfg := a.Config
	if cfg.Address == "" {
		return ErrNotLoggedIn
	}
	if t := os.Getenv("VAULT_TOKEN"); t != "" {
		a.Session = vault.Session{Token: t, User: "VAULT_TOKEN"}
	} else {
		raw, err := keychain.Get(sessionKey(cfg))
		if errors.Is(err, keychain.ErrNotFound) {
			return ErrNotLoggedIn
		}
		if err != nil {
			return err
		}
		if err := json.Unmarshal([]byte(raw), &a.Session); err != nil {
			return ErrNotLoggedIn
		}
		if !time.Now().Before(a.Session.Expires) {
			_ = keychain.Delete(sessionKey(cfg))
			copyFor(cfg, a.Session.User).remove()
			a.stopReuse(reuseShared)
			return ErrExpired
		}
		a.copy = copyFor(cfg, a.Session.User)
	}
	a.vault, err = vault.New(cfg, a.Session.Token)
	return err
}

// Login authenticates, then saves the settings and the session.
func Login(ctx context.Context, cfg config.Config, password string) (vault.Session, error) {
	c, err := vault.New(cfg, "")
	if err != nil {
		return vault.Session{}, err
	}
	s, err := c.Login(ctx, cfg.Username, password)
	if err != nil {
		return s, err
	}
	raw, err := json.Marshal(s)
	if err == nil {
		_, err = keychain.Set(sessionKey(cfg), string(raw), time.Until(s.Expires))
	}
	if err == nil {
		err = cfg.Save()
	}
	if err != nil {
		_ = c.Revoke(ctx) // do not leave a login behind that nobody can use
		_ = keychain.Delete(sessionKey(cfg))
		return s, fmt.Errorf("save the login: %w", err)
	}
	copyFor(cfg, s.User).remove() // permissions may have changed
	return s, nil
}

// Logout forgets the login here and ends it in Vault.
func (a *App) Logout(ctx context.Context) error {
	if os.Getenv("VAULT_TOKEN") != "" {
		return errors.New("this login comes from VAULT_TOKEN; unset that variable instead")
	}
	if a.LoginErr != nil {
		return a.LoginErr
	}
	a.stopReuse(reuseShared)
	rerr := a.vault.Revoke(ctx)
	a.copy.remove()
	if err := keychain.Delete(sessionKey(a.Config)); err != nil {
		return err
	}
	if rerr != nil && !errors.Is(rerr, vault.ErrDenied) {
		return fmt.Errorf("removed the login from this computer, but could not end it in Vault: %w", rerr)
	}
	return nil
}

// Check asks Vault whether the login still works.
func (a *App) Check(ctx context.Context) error {
	if a.LoginErr != nil {
		return a.LoginErr
	}
	if err := a.vault.Check(ctx); errors.Is(err, vault.ErrDenied) {
		return ErrExpired
	} else if err != nil {
		return err
	}
	return nil
}

// denied tells an ended login apart from a missing permission.
func (a *App) denied(ctx context.Context, msg string) error {
	if err := a.Check(ctx); err != nil {
		return err
	}
	return errors.New(msg)
}
