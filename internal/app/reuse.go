package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/sshexec"
)

// After the first connection to a server, OpenSSH keeps it open for a few
// minutes and later sessions share it. The shared connection is found through
// a socket whose name depends on everything that decided how to connect, so a
// changed server entry or a new login never matches an old connection.

const (
	reuseShared   = "v-" // logged in through Vault; stopped by logout
	reusePersonal = "p-"
)

func (a *App) reuseDir() string {
	if runtime.GOOS == "windows" || a.Config.Reuse != nil && !*a.Config.Reuse {
		return "" // Windows OpenSSH has no connection sharing
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "zapssh")
	}
	d, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(d, "zapssh", "ssh")
}

// reusePath returns "" when the connection must not be shared.
func (a *App) reusePath(r route) string {
	dir := a.reuseDir()
	if dir == "" {
		return ""
	}
	prefix, login := reusePersonal, []string(nil)
	if r.target.Env != inventory.Personal {
		if a.copy.path == "" {
			return "" // VAULT_TOKEN: there is no login to tie it to
		}
		prefix, login = reuseShared, []string{a.Config.Address, a.Config.Namespace, a.Session.User, a.Session.Expires.UTC().String()}
	}
	id, err := json.Marshal([]any{login, r.target.FullName(), r.target, r.bastion})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(id)
	path := filepath.Join(dir, prefix+hex.EncodeToString(sum[:10]))
	if len(path) > 85 || os.MkdirAll(dir, 0o700) != nil {
		return "" // Unix socket paths are limited, and ssh adds to this one
	}
	return path
}

// stopReuse makes later connections log in again. Open sessions keep running.
func (a *App) stopReuse(prefix string) {
	dir := a.reuseDir()
	if dir == "" {
		return
	}
	paths, _ := filepath.Glob(filepath.Join(dir, prefix+"*"))
	for _, p := range paths {
		sshexec.StopSharing(p)
		_ = os.Remove(p)
	}
}
