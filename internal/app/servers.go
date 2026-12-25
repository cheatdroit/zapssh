package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sync/errgroup"

	"velosh/internal/inventory"
	"velosh/internal/sshexec"
	"velosh/internal/vault"
)

// copyAge is how old the local copy may be before a list asks Vault again.
// Connecting always checks the server's entry with Vault, whatever its age.
const copyAge = 5 * time.Minute

// List is what the user may see. Warnings are problems that did not stop the
// rest from loading.
type List struct {
	Servers  []inventory.Server
	Warnings []error
}

// Servers returns personal and shared servers. Shared ones come from the local
// copy when it is recent enough and refresh is false.
func (a *App) Servers(ctx context.Context, refresh bool) (List, error) {
	personal, err := loadPersonal()
	if err != nil {
		return List{}, err
	}
	shared, err := a.shared(ctx, refresh)
	switch {
	case err == nil:
	case len(personal) == 0 && a.Config.Address == "":
		return List{}, errors.New("no servers yet; add your own with: velosh add, or use your team's with: velosh login")
	case len(personal) == 0:
		return List{}, err
	case a.Config.Address != "": // otherwise Vault is simply not used here
		shared.Warnings = append(shared.Warnings, fmt.Errorf("showing personal servers only: %w", err))
	}
	for _, s := range personal {
		shared.Servers = append(shared.Servers, s)
	}
	inventory.Sort(shared.Servers)
	return shared, nil
}

// Copied returns what is known without the network, for showing at once.
func (a *App) Copied() []inventory.Server {
	personal, _ := loadPersonal()
	list, _, _ := a.copy.load()
	for _, s := range personal {
		list = append(list, s)
	}
	inventory.Sort(list)
	return list
}

func (a *App) shared(ctx context.Context, refresh bool) (List, error) {
	if a.LoginErr != nil {
		return List{}, a.LoginErr
	}
	copied, saved, ok := a.copy.load()
	age := time.Since(saved)
	if ok && !refresh && age >= 0 && age < copyAge {
		return List{Servers: copied}, nil
	}
	l, err := a.fetch(ctx)
	if ok && errors.Is(err, vault.ErrUnreachable) {
		return List{Servers: copied, Warnings: []error{
			fmt.Errorf("%w; showing the list from %s", err, saved.Local().Format("2 Jan 15:04"))}}, nil
	}
	return l, err
}

// fetch reads every environment from Vault and updates the local copy.
func (a *App) fetch(ctx context.Context) (List, error) {
	envs, err := a.vault.Environments(ctx)
	switch {
	case errors.Is(err, vault.ErrDenied):
		a.copy.remove()
		return List{}, a.denied(ctx, "your account may not list servers; ask your Vault administrator")
	case errors.Is(err, vault.ErrNotFound):
		a.copy.remove()
		return List{}, fmt.Errorf("no server list found in Vault at %s/%s/inventory", a.Config.KVMount, a.Config.Prefix)
	case err != nil:
		return List{}, err
	}
	type result struct {
		raw     json.RawMessage
		servers map[string]inventory.Server
		err     error
	}
	results := make([]result, len(envs))
	var g errgroup.Group
	g.SetLimit(16)
	for i, env := range envs {
		g.Go(func() error {
			r := &results[i]
			if env == inventory.Personal {
				r.err = fmt.Errorf("the environment name %q is reserved for servers on this computer; rename it in Vault", env)
				return nil
			}
			if r.raw, _, r.err = a.vault.Inventory(ctx, env); r.err == nil {
				r.servers, r.err = inventory.Parse(env, r.raw)
			}
			return nil
		})
	}
	_ = g.Wait()
	var l List
	good := map[string]json.RawMessage{}
	for i, r := range results {
		switch {
		case errors.Is(r.err, vault.ErrDenied), errors.Is(r.err, vault.ErrNotFound):
			continue // not this user's environment, or its list was deleted
		case errors.Is(r.err, vault.ErrUnreachable), errors.Is(r.err, context.Canceled):
			return List{}, r.err
		case r.err != nil:
			l.Warnings = append(l.Warnings, r.err)
			continue
		}
		good[envs[i]] = r.raw
		for _, s := range r.servers {
			l.Servers = append(l.Servers, s)
		}
	}
	inventory.Sort(l.Servers)
	if len(l.Warnings) == 0 {
		a.copy.save(good) // an incomplete copy would hide the warning next time
	}
	return l, nil
}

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
		return route{}, fmt.Errorf("%w: %s; see: velosh list", errNoServer, name)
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

// login is what one hop needs. A personal password is not here: it is looked
// up or typed only once ssh has verified the server.
type login struct {
	key      *sshexec.Key
	password string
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
