// Package desktop is the desktop window: what it can ask for, its terminal
// sessions, and its page in web/. It does not depend on the toolkit that opens
// the window, which only cmd/zapssh-desktop knows.
package desktop

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"regexp"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/inventory"
)

//go:embed web
var files embed.FS

// Page is the window's page.
func Page() fs.FS {
	sub, err := fs.Sub(files, "web")
	if err != nil {
		panic(err) // the folder is part of the program
	}
	return sub
}

// Backend has a method for everything the page can ask for. All exported
// methods can be called from the page.
type Backend struct {
	version  string
	pickFile func(title string) (string, error)
	live     app.Live
}

// New makes a Backend. pickFile lets the user choose a file; its answer is
// empty if they changed their mind.
func New(version string, pickFile func(title string) (string, error)) *Backend {
	return &Backend{version: version, pickFile: pickFile}
}

// Server is one entry for the page.
type Server struct {
	ID        string `json:"id"` // environment/name
	Env       string `json:"env"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	User      string `json:"user"`
	Auth      string `json:"auth"`
	Principal string `json:"principal"`
	KeyFile   string `json:"keyFile"`
	Bastion   string `json:"bastion"`
}

func toPage(s inventory.Server) Server {
	return Server{s.FullName(), s.Env, s.Name, s.Host, s.Port, s.User, s.Auth, s.Principal, s.KeyFile, s.Bastion}
}

func allToPage(list []inventory.Server) []Server {
	out := make([]Server, len(list))
	for i, s := range list {
		out[i] = toPage(s)
	}
	return out
}

// State is what the page shows before anything is asked from the network.
type State struct {
	Version string   `json:"version"`
	Servers []Server `json:"servers"`
	Vault   Vault    `json:"vault"`
	// The login methods to offer, by kind of server.
	PersonalLogins []string `json:"personalLogins"`
	SharedLogins   []string `json:"sharedLogins"`
}

// Vault describes the login to Vault or OpenBao.
type Vault struct {
	Address  string `json:"address"`
	User     string `json:"user"`
	SignedIn bool   `json:"signedIn"`
	Expires  int64  `json:"expires"` // Unix milliseconds; 0 if not known
}

// State returns what is known at once.
func (b *Backend) State() State {
	list, _ := b.live.Copied()
	return State{
		Version:        b.version,
		Servers:        allToPage(list),
		Vault:          b.vault(),
		PersonalLogins: inventory.Logins(inventory.Personal),
		SharedLogins:   inventory.Logins(""),
	}
}

func (b *Backend) vault() Vault {
	_, st := b.live.Copied()
	address, user := b.live.Settings()
	v := Vault{Address: address, User: user, SignedIn: st.LoggedIn}
	if st.LoggedIn {
		v.User = st.User
	}
	if !st.Expires.IsZero() {
		v.Expires = st.Expires.UnixMilli()
	}
	return v
}

// List is a fresh server list.
type List struct {
	Servers  []Server `json:"servers"`
	Warnings []string `json:"warnings"`
	Vault    Vault    `json:"vault"`
}

// Refresh asks Vault for the current list.
func (b *Backend) Refresh(ctx context.Context) (List, error) {
	l, err := b.live.Refresh(ctx)
	if errors.Is(err, app.ErrNotLoggedIn) || errors.Is(err, app.ErrExpired) {
		err = nil // the page shows that already
	}
	out := List{Servers: allToPage(l.Servers), Vault: b.vault()}
	for _, w := range l.Warnings {
		if errors.Is(w, app.ErrNotLoggedIn) || errors.Is(w, app.ErrExpired) {
			continue
		}
		out.Warnings = append(out.Warnings, plain(w.Error()))
	}
	return out, plainError(err)
}

// Get returns a server's current entry, for editing.
func (b *Backend) Get(ctx context.Context, id string) (Server, error) {
	s, err := b.live.Get(ctx, id)
	return toPage(s), plainError(err)
}

// Entry is a filled-in server form.
type Entry struct {
	ID string `json:"id"` // the server being changed; empty to add one
	Server

	Password   string `json:"password"` // new logins to keep in Vault
	ImportKey  string `json:"importKey"`
	Passphrase string `json:"passphrase"`
}

// Save adds or changes a server and returns its ID.
func (b *Backend) Save(ctx context.Context, e Entry) (string, error) {
	var old inventory.Server
	if e.ID != "" {
		var err error
		if old, err = b.live.Get(ctx, e.ID); err != nil {
			return "", plainError(err)
		}
	}
	s, err := app.SaveEntry(ctx, b.live, old, app.Entry{
		Env: e.Env, Name: e.Name, Host: e.Host, Port: e.Port, User: e.User, Auth: e.Auth,
		Principal: e.Principal, KeyFile: e.KeyFile, Bastion: e.Bastion,
		Password: e.Password, ImportKey: e.ImportKey, Passphrase: e.Passphrase,
	})
	return s.FullName(), plainError(err)
}

// Remove deletes a server.
func (b *Backend) Remove(ctx context.Context, id string) error {
	s, err := b.live.Get(ctx, id)
	if err == nil {
		err = b.live.Remove(ctx, s)
	}
	return plainError(err)
}

// Forget deletes a personal server's saved password from this computer.
func (b *Backend) Forget(ctx context.Context, id string) error {
	s, err := b.live.Get(ctx, id)
	if err == nil {
		err = b.live.Forget(s)
	}
	return plainError(err)
}

// SignIn logs in to Vault or OpenBao.
func (b *Backend) SignIn(ctx context.Context, address, user, password string) (Vault, error) {
	if address == "" || user == "" || password == "" {
		return b.vault(), errors.New("fill in all three fields")
	}
	err := b.live.Login(ctx, address, user, password)
	return b.vault(), plainError(err)
}

// SignOut ends that login.
func (b *Backend) SignOut(ctx context.Context) (Vault, error) {
	err := b.live.Logout(ctx)
	return b.vault(), plainError(err)
}

// ChooseKeyFile lets the user pick a private key.
func (b *Backend) ChooseKeyFile() (string, error) { return b.pickFile("Choose a private key") }

// advice is what messages say to people at a command line.
var advice = regexp.MustCompile(`[;,.]? *(?:run|use|see|add your own with|To delete it): zapssh .*$`)

// plain removes advice that does not help in a window.
func plain(message string) string { return advice.ReplaceAllString(message, "") }

func plainError(err error) error {
	if err == nil {
		return nil
	}
	if p := plain(err.Error()); p != err.Error() {
		return errors.New(p)
	}
	return err
}
