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

// Servers returns the server list, from the local copy when it is recent
// enough and refresh is false.
func (a *App) Servers(ctx context.Context, refresh bool) (List, error) {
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
			if r.raw, r.err = a.vault.Inventory(ctx, env); r.err == nil {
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

var errNoServer = errors.New("no such server")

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
	raw, err := a.vault.Inventory(ctx, env)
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

// prepare finds a server and gets its certificates.
//
// When the local copy knows the server, the certificates are requested at the
// same time as the current entry. They are used only if the entry has not
// changed, so a stale copy costs time but never decides where to connect.
func (a *App) prepare(ctx context.Context, name string) (route, []*sshexec.Key, error) {
	env, short, full := strings.Cut(name, "/")
	if full && !(inventory.ValidName(env) && inventory.ValidName(short)) || !full && !inventory.ValidName(name) {
		return route{}, nil, fmt.Errorf("%q is not a valid server name", name)
	}

	copied, _, _ := a.copy.load()
	guess, guessErr := pick(copied, name)
	if guessErr != nil && !full {
		// Unknown or ambiguous here, so look in every environment.
		l, err := a.fetch(ctx)
		if err != nil {
			return route{}, nil, err
		}
		r, err := pick(l.Servers, name)
		if len(l.Warnings) > 0 {
			// The name might also exist in the list that could not be read.
			return route{}, nil, fmt.Errorf("%w; use the full name, environment/%s", errors.Join(l.Warnings...), name)
		}
		if err != nil {
			return route{}, nil, err
		}
		keys, err := a.keys(ctx, r)
		return r, keys, err
	}
	if guessErr != nil {
		r, err := a.current(ctx, env, short)
		if err != nil {
			return route{}, nil, err
		}
		keys, err := a.keys(ctx, r)
		return r, keys, err
	}

	type signed struct {
		keys []*sshexec.Key
		err  error
	}
	early := make(chan signed, 1)
	earlyCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		keys, err := a.keys(earlyCtx, guess)
		early <- signed{keys, err}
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
		keys, err := a.keys(ctx, r)
		return r, keys, err
	}
	s := <-early
	return r, s.keys, s.err
}

// keys gets a fresh certificate for each hop, in parallel.
func (a *App) keys(ctx context.Context, r route) ([]*sshexec.Key, error) {
	hops := []inventory.Server{r.target}
	if r.bastion != nil {
		hops = append(hops, *r.bastion)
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
	r, keys, err := a.prepare(ctx, name)
	if err != nil {
		return 0, err
	}
	o.Target, o.Bastion, o.Keys = r.target, r.bastion, keys
	return sshexec.Run(ctx, o)
}
