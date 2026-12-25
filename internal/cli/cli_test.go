package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// zapssh runs one command as a user would, without a Vault.
func zapssh(t *testing.T, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	root := newRoot()
	root.SetArgs(args)
	root.SetIn(strings.NewReader(""))
	root.SetOut(&out)
	root.SetErr(&out)
	err := root.ExecuteContext(t.Context())
	return out.String(), err
}

func TestPersonalServers(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ZAPSSH_CONFIG", filepath.Join(dir, "config.yaml"))
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("LocalAppData", dir)
	t.Setenv("XDG_RUNTIME_DIR", "")
	key := filepath.Join(dir, "id")
	if err := os.WriteFile(key, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	for _, step := range []struct {
		args string
		want string // in the output or the error
		ok   bool
	}{
		{"list", "zapssh add", false},
		{"add nas --host 10.0.0.2 --user admin", "Added personal/nas", true},
		{"add nas --host 10.0.0.2 --user admin", "already exists", false},
		{"add -- -x", "not a valid server name", false},
		{"add uat/x --host h --user u", "zapssh login", false},
		{"add pem --host 10.0.0.3 --user u --key-file " + key, "Added personal/pem", true},
		{"add k --host h --user u --import-key " + key, "not a usable private key", false},
		{"list", "agent", true},
		{"edit nas", "say what to change", false},
		{"edit nas --new-password", "zapssh forget", false},
		{"edit nas --host 10.0.0.9 --port 2200", "Changed personal/nas", true},
		{"list nas", "10.0.0.9:2200", true},
		{"edit pem --login password", "Changed", true}, // must drop the key file
		{"forget nas", "Deleted", true},
		{"remove nas --yes", "Removed personal/nas", true},
		{"remove nas --yes", "no such server", false},
	} {
		out, err := zapssh(t, strings.Fields(step.args)...)
		if err != nil {
			out += err.Error()
		}
		if (err == nil) != step.ok || !strings.Contains(out, step.want) {
			t.Errorf("zapssh %s: ok=%v\n%s", step.args, err == nil, out)
		}
	}
}
