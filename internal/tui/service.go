package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/config"
	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/tty"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// status describes the Vault login for the header.
type status struct {
	used     bool // a Vault address is set
	loggedIn bool
	user     string
	expires  time.Time
}

// service is what the screens need from the app package. Every call opens the
// app again, as a new command would, so an ended login is always noticed.
type service interface {
	copied() ([]inventory.Server, status)
	refresh(ctx context.Context) (app.List, error)
	connect(ctx context.Context, name string) (app.Outcome, error)
	get(ctx context.Context, name string) (inventory.Server, error)
	add(ctx context.Context, s inventory.Server, cred *vault.Credential) error
	edit(ctx context.Context, env, name string, cred *vault.Credential, update func(*inventory.Server)) error
	remove(ctx context.Context, s inventory.Server) error
	login(ctx context.Context, address, user, password string) error
	settings() (address, user string)
}

type live struct{}

func (live) copied() ([]inventory.Server, status) {
	a, err := app.Open()
	if err != nil {
		return nil, status{}
	}
	return a.Copied(), status{
		used:     a.Config.Address != "",
		loggedIn: a.LoginErr == nil,
		user:     a.Session.User,
		expires:  a.Session.Expires,
	}
}

func (live) refresh(ctx context.Context) (app.List, error) {
	a, err := app.Open()
	if err != nil {
		return app.List{}, err
	}
	return a.Servers(ctx, true)
}

// connect runs while the TUI has handed the terminal over.
func (live) connect(ctx context.Context, name string) (app.Outcome, error) {
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	defer context.AfterFunc(ctx, tty.Cancel)()
	fmt.Fprintf(os.Stdout, "Connecting to %s...\n", name)
	a, err := app.Open()
	var out app.Outcome
	if err == nil {
		out, err = a.Connect(ctx, name, sshexec.Options{Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr})
	}
	if errors.Is(err, context.Canceled) || out.Code == 130 && err == nil {
		return app.Outcome{}, nil
	}
	if err != nil || out.Code == 255 {
		// Going back at once would hide what ssh printed.
		for _, n := range out.Notes {
			fmt.Fprintln(os.Stderr, "zapssh:", n)
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "zapssh:", err)
		}
		_, _ = tty.Ask("\nPress Enter to go back to the list. ", false)
	}
	return out, err
}

func (live) get(ctx context.Context, name string) (inventory.Server, error) {
	a, err := app.Open()
	if err != nil {
		return inventory.Server{}, err
	}
	return a.Get(ctx, name)
}

func (live) add(ctx context.Context, s inventory.Server, cred *vault.Credential) error {
	a, err := app.Open()
	if err != nil {
		return err
	}
	return a.Add(ctx, s, cred)
}

func (live) edit(ctx context.Context, env, name string, cred *vault.Credential, update func(*inventory.Server)) error {
	a, err := app.Open()
	if err != nil {
		return err
	}
	return a.Edit(ctx, env, name, cred, update)
}

func (live) remove(ctx context.Context, s inventory.Server) error {
	a, err := app.Open()
	if err != nil {
		return err
	}
	return a.Remove(ctx, s)
}

func (live) login(ctx context.Context, address, user, password string) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	cfg.Address, cfg.Username = config.CleanAddress(address), user
	_, err = app.Login(ctx, cfg, password)
	return err
}

func (live) settings() (address, user string) {
	cfg, _ := config.Load()
	return cfg.Address, cfg.Username
}
