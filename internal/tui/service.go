package tui

import (
	"context"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/vault"
)

// service is what the screens need from the app package; app.Live
// provides it.
type service interface {
	Copied() ([]inventory.Server, app.Status)
	Refresh(ctx context.Context) (app.List, error)
	Connect(ctx context.Context, name string, t sshexec.Terminal) (app.Outcome, error)
	Get(ctx context.Context, name string) (inventory.Server, error)
	Add(ctx context.Context, s inventory.Server, cred *vault.Credential) error
	Edit(ctx context.Context, env, name string, cred *vault.Credential, update func(*inventory.Server)) error
	Remove(ctx context.Context, s inventory.Server) error
	Login(ctx context.Context, address, user, password string) error
	Settings() (address, user string)
}
