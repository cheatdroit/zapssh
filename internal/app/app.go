// Package app holds everything the command line and the TUI share.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"velosh/internal/config"
	"velosh/internal/inventory"
	"velosh/internal/keychain"
	"velosh/internal/sshexec"
	"velosh/internal/vault"
)

// Errors shown to the user as they are.
var (
	ErrNotLoggedIn = errors.New("you are not logged in; run: velosh login")
	ErrExpired     = errors.New("your login expired; run: velosh login")
)

// App is one invocation's state.
type App struct {
	Config  config.Config
	Session vault.Session
	vault   *vault.Client
}

func sessionKey(c config.Config) string { return "session|" + c.Address + "|" + c.Namespace }

// Open loads the settings and the saved login. It makes no network request.
func Open() (*App, error) {
	cfg, err := config.Load()
	if err != nil {
		return nil, err
	}
	a := &App{Config: cfg}
	if cfg.Address == "" {
		return nil, ErrNotLoggedIn
	}
	if t := os.Getenv("VAULT_TOKEN"); t != "" {
		a.Session = vault.Session{Token: t, User: "VAULT_TOKEN"}
	} else {
		raw, err := keychain.Get(sessionKey(cfg))
		if errors.Is(err, keychain.ErrNotFound) {
			return nil, ErrNotLoggedIn
		}
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(raw), &a.Session); err != nil {
			return nil, ErrNotLoggedIn
		}
		if !time.Now().Before(a.Session.Expires) {
			_ = keychain.Delete(sessionKey(cfg))
			return nil, ErrExpired
		}
	}
	a.vault, err = vault.New(cfg, a.Session.Token)
	return a, err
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
		err = keychain.Set(sessionKey(cfg), string(raw), time.Until(s.Expires))
	}
	if err == nil {
		err = cfg.Save()
	}
	if err != nil {
		_ = c.Revoke(ctx) // do not leave a login behind that nobody can use
		_ = keychain.Delete(sessionKey(cfg))
		return s, fmt.Errorf("save the login: %w", err)
	}
	return s, nil
}

// Logout forgets the login here and ends it in Vault.
func (a *App) Logout(ctx context.Context) error {
	if os.Getenv("VAULT_TOKEN") != "" {
		return errors.New("this login comes from VAULT_TOKEN; unset that variable instead")
	}
	rerr := a.vault.Revoke(ctx)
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

// Servers returns every server the user may see. Problems with one
// environment are returned as warnings so the others still work.
func (a *App) Servers(ctx context.Context) (list []inventory.Server, warnings []error, err error) {
	envs, err := a.vault.Environments(ctx)
	if errors.Is(err, vault.ErrDenied) {
		return nil, nil, a.denied(ctx, "your account may not list servers; ask your Vault administrator")
	}
	if errors.Is(err, vault.ErrNotFound) {
		return nil, nil, fmt.Errorf("no server list found in Vault at %s/%s/inventory", a.Config.KVMount, a.Config.Prefix)
	}
	if err != nil {
		return nil, nil, err
	}
	type result struct {
		servers map[string]inventory.Server
		err     error
	}
	results := make([]result, len(envs))
	var g errgroup.Group
	g.SetLimit(16)
	for i, env := range envs {
		g.Go(func() error {
			raw, err := a.vault.Inventory(ctx, env)
			if err == nil {
				results[i].servers, err = inventory.Parse(env, raw)
			}
			results[i].err = err
			return nil
		})
	}
	_ = g.Wait()
	for _, r := range results {
		if errors.Is(r.err, vault.ErrDenied) || errors.Is(r.err, vault.ErrNotFound) {
			continue // not this user's environment, or its list was deleted
		}
		if r.err != nil {
			warnings = append(warnings, r.err)
			continue
		}
		for _, s := range r.servers {
			list = append(list, s)
		}
	}
	inventory.Sort(list)
	return list, warnings, nil
}

// Find resolves "environment/name" or an unambiguous short name, and the
// server's bastion if it has one.
func (a *App) Find(ctx context.Context, name string) (inventory.Server, *inventory.Server, error) {
	var none inventory.Server
	var all []inventory.Server
	env, short, full := strings.Cut(name, "/")
	if full {
		if !inventory.ValidName(env) || !inventory.ValidName(short) {
			return none, nil, fmt.Errorf("%q is not a valid server name", name)
		}
		raw, err := a.vault.Inventory(ctx, env)
		switch {
		case errors.Is(err, vault.ErrDenied):
			return none, nil, a.denied(ctx, fmt.Sprintf("your account isn't allowed to use %s; ask your Vault administrator", env))
		case errors.Is(err, vault.ErrNotFound):
			return none, nil, fmt.Errorf("there is no environment called %s", env)
		case err != nil:
			return none, nil, err
		}
		servers, err := inventory.Parse(env, raw)
		if err != nil {
			return none, nil, err
		}
		for _, s := range servers {
			all = append(all, s)
		}
	} else {
		short = name
		list, warnings, err := a.Servers(ctx)
		if err != nil {
			return none, nil, err
		}
		if len(warnings) > 0 {
			// The name might also exist in the list that could not be read.
			return none, nil, fmt.Errorf("%w; use the full name, environment/%s", errors.Join(warnings...), name)
		}
		all = list
	}
	var matches []inventory.Server
	for _, s := range all {
		if s.Name == short {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return none, nil, fmt.Errorf("no server called %s; see: velosh list", name)
	}
	if len(matches) > 1 {
		inventory.Sort(matches)
		names := make([]string, len(matches))
		for i, m := range matches {
			names[i] = m.FullName()
		}
		return none, nil, fmt.Errorf("%s matches more than one server: %s", name, strings.Join(names, ", "))
	}
	target := matches[0]
	for _, s := range all {
		if target.Bastion != "" && s.Env == target.Env && s.Name == target.Bastion {
			return target, &s, nil
		}
	}
	return target, nil, nil
}

// Keys gets a fresh certificate for each hop, in parallel.
func (a *App) Keys(ctx context.Context, target inventory.Server, bastion *inventory.Server) ([]*sshexec.Key, error) {
	hops := []inventory.Server{target}
	if bastion != nil {
		hops = append(hops, *bastion)
	}
	keys := make([]*sshexec.Key, len(hops))
	g, gctx := errgroup.WithContext(ctx)
	for i, s := range hops {
		g.Go(func() error {
			k, err := sshexec.NewKey()
			if err != nil {
				return err
			}
			signed, err := a.vault.SignKey(gctx, s.Role, s.Principal, k.PublicKey())
			switch {
			case errors.Is(err, vault.ErrDenied):
				return a.denied(ctx, fmt.Sprintf("your account isn't allowed to connect to %s; ask your Vault administrator", s.FullName()))
			case errors.Is(err, vault.ErrNotFound):
				return fmt.Errorf("Vault has no SSH role %q, which %s needs", s.Role, s.FullName())
			case err != nil:
				return fmt.Errorf("get a certificate for %s: %w", s.FullName(), err)
			}
			keys[i] = k
			return k.SetCertificate(signed)
		})
	}
	return keys, g.Wait()
}

// Connect opens a session and returns its exit code. o supplies the command
// and streams; the server and keys are filled in here.
func (a *App) Connect(ctx context.Context, name string, o sshexec.Options) (int, error) {
	target, bastion, err := a.Find(ctx, name)
	if err != nil {
		return 0, err
	}
	o.Target, o.Bastion = target, bastion
	if o.Keys, err = a.Keys(ctx, target, bastion); err != nil {
		return 0, err
	}
	return sshexec.Run(ctx, o)
}
