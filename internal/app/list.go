package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/vault"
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
		return List{}, errors.New("no servers yet; add your own with: zapssh add, or use your team's with: zapssh login")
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
