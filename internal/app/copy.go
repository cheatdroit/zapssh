package app

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"time"

	"velosh/internal/config"
	"velosh/internal/inventory"
)

// listCopy is the local copy of the shared server list. It holds names,
// addresses and users, never credentials. The copy only makes things faster,
// so failing to read or write it is not an error.
type listCopy struct{ path string }

type copyFile struct {
	Version      int                        `json:"version"`
	Saved        time.Time                  `json:"saved"`
	Environments map[string]json.RawMessage `json:"environments"`
}

// copyFor names a separate file per Vault and user, so that one user never
// sees a list fetched with another's permissions.
func copyFor(c config.Config, user string) listCopy {
	dir, err := os.UserCacheDir()
	if err != nil {
		return listCopy{}
	}
	id, _ := json.Marshal([]string{c.Address, c.Namespace, c.KVMount, c.Prefix, user})
	sum := sha256.Sum256(id)
	return listCopy{filepath.Join(dir, "velosh", "servers-"+hex.EncodeToString(sum[:12])+".json")}
}

// load returns the copied servers and when they were saved. Entries are
// validated again, exactly like ones from Vault.
func (l listCopy) load() ([]inventory.Server, time.Time, bool) {
	if l.path == "" {
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(l.path)
	if err != nil {
		return nil, time.Time{}, false
	}
	var f copyFile
	if json.Unmarshal(data, &f) != nil || f.Version != 1 {
		return nil, time.Time{}, false
	}
	var list []inventory.Server
	for env, raw := range f.Environments {
		servers, err := inventory.Parse(env, raw)
		if err != nil {
			return nil, time.Time{}, false
		}
		for _, s := range servers {
			list = append(list, s)
		}
	}
	inventory.Sort(list)
	return list, f.Saved, true
}

func (l listCopy) save(envs map[string]json.RawMessage) {
	if l.path == "" {
		return
	}
	data, err := json.Marshal(copyFile{Version: 1, Saved: time.Now(), Environments: envs})
	if err != nil {
		return
	}
	dir := filepath.Dir(l.path)
	if os.MkdirAll(dir, 0o700) != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".servers-*") // created with mode 0600
	if err != nil {
		return
	}
	defer os.Remove(tmp.Name())
	_, werr := tmp.Write(data)
	if cerr := tmp.Close(); werr == nil && cerr == nil {
		_ = os.Rename(tmp.Name(), l.path)
	}
}

func (l listCopy) remove() {
	if l.path != "" {
		_ = os.Remove(l.path)
	}
}
