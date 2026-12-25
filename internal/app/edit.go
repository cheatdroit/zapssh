package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/keychain"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// Get returns a server's current entry and its bastion's name, from Vault for
// shared servers.
func (a *App) Get(ctx context.Context, name string) (inventory.Server, error) {
	r, err := a.locate(ctx, name)
	return r.target, err
}

// Add saves a new server. cred is stored in Vault if it is not nil.
func (a *App) Add(ctx context.Context, s inventory.Server, cred *vault.Credential) error {
	return a.change(ctx, s.Env, cred, s.Name, func(servers map[string]inventory.Server) error {
		if _, ok := servers[s.Name]; ok {
			return fmt.Errorf("%s already exists; use: zapssh edit %s", s.FullName(), s.FullName())
		}
		servers[s.Name] = s
		return nil
	})
}

// Edit applies update to an existing server's latest entry.
func (a *App) Edit(ctx context.Context, env, name string, cred *vault.Credential, update func(*inventory.Server)) error {
	return a.change(ctx, env, cred, name, func(servers map[string]inventory.Server) error {
		s, ok := servers[name]
		if !ok {
			return fmt.Errorf("%w: %s/%s", errNoServer, env, name)
		}
		update(&s)
		servers[name] = s
		return nil
	})
}

// RemoveQuestion is what to confirm before Remove.
func RemoveQuestion(s inventory.Server) string {
	if s.Env == inventory.Personal {
		return "Remove " + s.FullName() + "?"
	}
	return "Remove " + s.FullName() + " for everyone who uses it?"
}

// Remove deletes a server and any saved or stored password it has.
func (a *App) Remove(ctx context.Context, s inventory.Server) error {
	err := a.change(ctx, s.Env, nil, s.Name, func(servers map[string]inventory.Server) error {
		if _, ok := servers[s.Name]; !ok {
			return fmt.Errorf("%w: %s", errNoServer, s.FullName())
		}
		for _, other := range servers {
			if other.Bastion == s.Name {
				return fmt.Errorf("%s is the bastion of %s; change that server first", s.FullName(), other.FullName())
			}
		}
		delete(servers, s.Name)
		return nil
	})
	if err != nil {
		return err
	}
	switch s.Auth {
	case inventory.AuthPassword:
		return a.Forget(s)
	case inventory.AuthVaultPassword, inventory.AuthVaultKey:
		if err := a.vault.DeleteCredential(ctx, s.Env, s.Name); err != nil {
			return fmt.Errorf("the server was removed, but its login is still stored in Vault: %w", err)
		}
	}
	return nil
}

// change edits one environment's list. A shared list is written only if nobody
// changed it in the meantime, and only if the result is valid.
func (a *App) change(ctx context.Context, env string, cred *vault.Credential, name string, edit func(map[string]inventory.Server) error) error {
	if env == inventory.Personal {
		servers, err := loadPersonal()
		if err != nil {
			return err
		}
		if err := edit(servers); err != nil {
			return err
		}
		a.stopReuse(reusePersonal)
		return savePersonal(servers)
	}
	if a.LoginErr != nil {
		return a.LoginErr
	}
	if !inventory.ValidName(env) {
		return fmt.Errorf("%q is not a valid environment name", env)
	}
	denied := func(err error) error {
		if errors.Is(err, vault.ErrDenied) {
			return a.denied(ctx, fmt.Sprintf("your account may not change servers in %s; ask your Vault administrator", env))
		}
		return err
	}
	servers := map[string]inventory.Server{}
	raw, version, err := a.vault.Inventory(ctx, env)
	if err == nil {
		servers, err = inventory.Parse(env, raw)
	} else if errors.Is(err, vault.ErrNotFound) {
		err = nil // the first server of a new environment
	}
	if err != nil {
		return denied(err)
	}
	if err := edit(servers); err != nil {
		return err
	}
	out, err := inventory.Encode(servers)
	if err != nil {
		return err
	}
	if _, err := inventory.Parse(env, out); err != nil {
		return err
	}
	if cred != nil {
		if err := a.vault.WriteCredential(ctx, env, name, *cred); err != nil {
			return denied(err)
		}
	}
	a.copy.remove()
	a.stopReuse(reuseShared) // so the next connection tests the change
	return denied(a.vault.WriteInventory(ctx, env, out, version))
}

// passwordKey includes the address, so a saved password is never sent to a
// different server after an entry is edited.
func passwordKey(s inventory.Server) string {
	return fmt.Sprintf("password|%s@%s|%d", s.User, strings.ToLower(s.Host), s.Port)
}

// Forget deletes a saved password from the keychain.
func (a *App) Forget(s inventory.Server) error {
	a.stopReuse(reusePersonal)
	return keychain.Delete(passwordKey(s))
}
