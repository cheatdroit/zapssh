package app

import (
	"context"
	"time"

	"github.com/cheatdroit/zapssh/internal/config"
	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/monitor"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// Status describes the Vault login.
type Status struct {
	Used     bool // a Vault address is set
	LoggedIn bool
	User     string
	Expires  time.Time
}

// Live is what the windows need from this package. Every call opens the app
// again, as a new command would, so an ended login is always noticed.
type Live struct{}

func (Live) Copied() ([]inventory.Server, Status) {
	a, err := Open()
	if err != nil {
		return nil, Status{}
	}
	return a.Copied(), Status{
		Used:     a.Config.Address != "",
		LoggedIn: a.LoginErr == nil,
		User:     a.Session.User,
		Expires:  a.Session.Expires,
	}
}

func (Live) Refresh(ctx context.Context) (List, error) {
	a, err := Open()
	if err != nil {
		return List{}, err
	}
	return a.Servers(ctx, true)
}

func (Live) Connect(ctx context.Context, name string, t sshexec.Terminal) (Outcome, error) {
	a, err := Open()
	if err != nil {
		return Outcome{}, err
	}
	return a.Connect(ctx, name, sshexec.Options{Terminal: t})
}

// Watch shows how busy a server is until ctx ends. It uses saved logins only,
// and never asks the user anything.
func (Live) Watch(ctx context.Context, name string, show func(monitor.Stats)) error {
	a, err := Open()
	if err != nil {
		return err
	}
	_, err = a.Connect(ctx, name, sshexec.Options{Terminal: monitor.New(ctx, show), Command: monitor.Command, Quiet: true})
	return err
}

func (Live) Get(ctx context.Context, name string) (inventory.Server, error) {
	a, err := Open()
	if err != nil {
		return inventory.Server{}, err
	}
	return a.Get(ctx, name)
}

func (Live) Add(ctx context.Context, s inventory.Server, cred *vault.Credential) error {
	a, err := Open()
	if err != nil {
		return err
	}
	return a.Add(ctx, s, cred)
}

func (Live) Edit(ctx context.Context, env, name string, cred *vault.Credential, update func(*inventory.Server)) error {
	a, err := Open()
	if err != nil {
		return err
	}
	return a.Edit(ctx, env, name, cred, update)
}

func (Live) Remove(ctx context.Context, s inventory.Server) error {
	a, err := Open()
	if err != nil {
		return err
	}
	return a.Remove(ctx, s)
}

func (Live) Login(ctx context.Context, address, user, password string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	cfg.Address, cfg.Username = config.CleanAddress(address), user
	_, err = Login(ctx, cfg, password)
	return err
}

func (Live) Settings() (address, user string) {
	cfg, _ := config.Load()
	return cfg.Address, cfg.Username
}

func (Live) Forget(s inventory.Server) error {
	a, err := Open()
	if err != nil {
		return err
	}
	return a.Forget(s)
}

func (Live) Logout(ctx context.Context) error {
	a, err := Open()
	if err != nil {
		return err
	}
	return a.Logout(ctx)
}
