package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// route is a server and, if it needs one, its bastion.
type route struct {
	target  inventory.Server
	bastion *inventory.Server
}

func (r route) equal(o route) bool {
	if (r.bastion == nil) != (o.bastion == nil) {
		return false
	}
	return r.target == o.target && (r.bastion == nil || *r.bastion == *o.bastion)
}

var (
	errNoServer = errors.New("no such server")
	errBadName  = errors.New("not a valid server name")
)

// pick resolves "environment/name" or an unambiguous short name.
func pick(all []inventory.Server, name string) (route, error) {
	var matches []inventory.Server
	for _, s := range all {
		if s.FullName() == name || s.Name == name {
			matches = append(matches, s)
		}
	}
	if len(matches) == 0 {
		return route{}, fmt.Errorf("%w: %s; see: zapssh list", errNoServer, name)
	}
	if len(matches) > 1 {
		names := make([]string, len(matches))
		for i, m := range matches {
			names[i] = m.FullName()
		}
		return route{}, fmt.Errorf("%s matches more than one server: %s", name, strings.Join(names, ", "))
	}
	r := route{target: matches[0]}
	for _, s := range all {
		if r.target.Bastion != "" && s.Env == r.target.Env && s.Name == r.target.Bastion {
			r.bastion = &s
		}
	}
	return r, nil
}

// current reads a server's entry from Vault by its full name.
func (a *App) current(ctx context.Context, env, name string) (route, error) {
	raw, _, err := a.vault.Inventory(ctx, env)
	switch {
	case errors.Is(err, vault.ErrDenied):
		a.copy.remove() // access changed, so the copy is wrong
		return route{}, a.denied(ctx, fmt.Sprintf("your account isn't allowed to use %s; ask your Vault administrator", env))
	case errors.Is(err, vault.ErrNotFound):
		a.copy.remove()
		return route{}, fmt.Errorf("there is no environment called %s", env)
	case err != nil:
		return route{}, err
	}
	servers, err := inventory.Parse(env, raw)
	if err != nil {
		return route{}, err
	}
	var all []inventory.Server
	for _, s := range servers {
		all = append(all, s)
	}
	return pick(all, env+"/"+name)
}

func checkName(name string) error {
	env, short, full := strings.Cut(name, "/")
	if full && !(inventory.ValidName(env) && inventory.ValidName(short)) || !full && !inventory.ValidName(name) {
		return fmt.Errorf("%w: %q", errBadName, name)
	}
	return nil
}

// known looks a name up without the network: among personal servers and in the
// local copy. personal reports that no more checking is needed.
func (a *App) known(name string) (r route, personal bool, err error) {
	if err := checkName(name); err != nil {
		return r, false, err
	}
	mine, err := loadPersonal()
	if err != nil {
		return r, false, err
	}
	var all []inventory.Server
	for _, s := range mine {
		all = append(all, s)
	}
	copied, _, _ := a.copy.load()
	r, err = pick(append(all, copied...), name)
	if err == nil && r.target.Env == inventory.Personal {
		return r, true, nil
	}
	if a.LoginErr != nil || strings.HasPrefix(name, inventory.Personal+"/") {
		if err == nil || errors.Is(err, errNoServer) && a.LoginErr != nil && a.Config.Address != "" && !strings.HasPrefix(name, inventory.Personal+"/") {
			err = a.LoginErr // it may be a shared server
		}
		return r, true, err
	}
	return r, false, err
}

// locate returns a server's current entry, without its login.
func (a *App) locate(ctx context.Context, name string) (route, error) {
	guess, done, err := a.known(name)
	if done || errors.Is(err, errBadName) {
		return guess, err
	}
	if err == nil {
		return a.current(ctx, guess.target.Env, guess.target.Name)
	}
	if env, short, full := strings.Cut(name, "/"); full {
		return a.current(ctx, env, short)
	}
	// Unknown or ambiguous here, so look in every environment.
	l, err := a.Servers(ctx, true)
	if err != nil {
		return route{}, err
	}
	if len(l.Warnings) > 0 {
		// The name might also exist in the list that could not be read.
		return route{}, fmt.Errorf("%w; use the full name, environment/%s", errors.Join(l.Warnings...), name)
	}
	return pick(l.Servers, name)
}
