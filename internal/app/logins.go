package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// login is what one hop needs. A personal password is not here: it is looked
// up or typed only once ssh has verified the server.
type login struct {
	key      *sshexec.Key
	password string
}

// prepare finds a server and gets the logins for it and its bastion.
//
// When the local copy knows the server, the logins are requested at the same
// time as the current entry. They are used only if the entry has not changed,
// so a stale copy costs time but never decides where to connect.
func (a *App) prepare(ctx context.Context, name string) (route, []login, error) {
	guess, done, err := a.known(name)
	if errors.Is(err, errBadName) || done && err != nil {
		return route{}, nil, err
	}
	if done || err != nil {
		r := guess
		if !done {
			if r, err = a.locate(ctx, name); err != nil {
				return route{}, nil, err
			}
		}
		logins, err := a.logins(ctx, r)
		return r, logins, err
	}

	type early struct {
		logins []login
		err    error
	}
	ch := make(chan early, 1)
	earlyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		logins, err := a.logins(earlyCtx, guess)
		ch <- early{logins, err}
	}()
	r, err := a.current(ctx, guess.target.Env, guess.target.Name)
	if err != nil {
		if errors.Is(err, errNoServer) {
			a.copy.remove()
		}
		return route{}, nil, err
	}
	if !r.equal(guess) {
		a.copy.remove()
		logins, err := a.logins(ctx, r)
		return r, logins, err
	}
	e := <-ch
	return r, e.logins, e.err
}

// logins gets what each hop needs from Vault, in parallel.
func (a *App) logins(ctx context.Context, r route) ([]login, error) {
	hops := []inventory.Server{r.target}
	if r.bastion != nil {
		hops = append(hops, *r.bastion)
	}
	out := make([]login, len(hops))
	g, gctx := errgroup.WithContext(ctx)
	for i, s := range hops {
		g.Go(func() (err error) {
			switch s.Auth {
			case inventory.AuthCertificate:
				out[i].key, err = a.certificate(gctx, ctx, s)
			case inventory.AuthVaultPassword, inventory.AuthVaultKey:
				out[i], err = a.stored(gctx, ctx, s)
			}
			return err
		})
	}
	return out, g.Wait()
}

// certificate and stored take a second context for telling an ended login
// from a missing permission, because the first is cancelled as soon as any
// hop fails.
func (a *App) certificate(ctx, checkCtx context.Context, s inventory.Server) (*sshexec.Key, error) {
	k, err := sshexec.NewKey()
	if err != nil {
		return nil, err
	}
	signed, err := a.vault.SignKey(ctx, s.Role, s.Principal, k.PublicKey())
	switch {
	case errors.Is(err, vault.ErrDenied):
		return nil, a.denied(checkCtx, fmt.Sprintf("your account isn't allowed to connect to %s; ask your Vault administrator", s.FullName()))
	case errors.Is(err, vault.ErrNotFound):
		return nil, fmt.Errorf("Vault has no SSH role %q, which %s needs", s.Role, s.FullName())
	case err != nil:
		return nil, fmt.Errorf("get a certificate for %s: %w", s.FullName(), err)
	}
	return k, k.SetCertificate(signed)
}

func (a *App) stored(ctx, checkCtx context.Context, s inventory.Server) (login, error) {
	cred, err := a.vault.Credential(ctx, s.Env, s.Name)
	switch {
	case errors.Is(err, vault.ErrDenied):
		return login{}, a.denied(checkCtx, fmt.Sprintf("your account isn't allowed to use the login for %s; ask your Vault administrator", s.FullName()))
	case errors.Is(err, vault.ErrNotFound):
		return login{}, fmt.Errorf("Vault has no stored login for %s", s.FullName())
	case err != nil:
		return login{}, fmt.Errorf("get the login for %s: %w", s.FullName(), err)
	}
	if s.Auth == inventory.AuthVaultPassword {
		if cred.Password == "" || strings.ContainsAny(cred.Password, "\r\n") {
			return login{}, fmt.Errorf("the login stored in Vault for %s has no usable password", s.FullName())
		}
		return login{password: cred.Password}, nil
	}
	k, err := sshexec.ParseKey(cred.PrivateKey, cred.Passphrase)
	if err != nil {
		return login{}, fmt.Errorf("the private key stored in Vault for %s can't be used; check the key and its passphrase", s.FullName())
	}
	return login{key: k}, nil
}
