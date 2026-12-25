package inventory

import (
	"encoding/json"
	"testing"
)

func doc(t *testing.T, change map[string]any) []byte {
	t.Helper()
	s := map[string]any{"host": "10.0.0.1", "user": "deploy", "auth": "certificate", "principal": "uat-deploy"}
	for k, v := range change {
		s[k] = v
	}
	b, err := json.Marshal(map[string]any{"version": 1, "servers": map[string]any{"web": s}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParse(t *testing.T) {
	got, err := Parse("uat", doc(t, nil))
	if err != nil {
		t.Fatal(err)
	}
	if s := got["web"]; s.Port != 22 || s.Role != "uat" || s.FullName() != "uat/web" {
		t.Errorf("defaults: %+v", s)
	}
	for _, h := range []string{"web.example.com", "::1", "fd00::12", "a"} {
		if _, err := Parse("uat", doc(t, map[string]any{"host": h})); err != nil {
			t.Errorf("host %q: %v", h, err)
		}
	}
}

// Every one of these could otherwise change what ssh does.
func TestParseRefusesUnsafeValues(t *testing.T) {
	bad := []map[string]any{
		{"host": "-oProxyCommand=evil"}, {"host": "a\n  ProxyCommand evil"}, {"host": "a b"}, {"host": "%h"}, {"host": "${HOME}"}, {"host": ""}, {"host": "fe80::1%x\ny"},
		{"user": "-l"}, {"user": "a\nProxyCommand evil"}, {"user": "a b"}, {"user": ""}, {"user": "root\n"},
		{"port": 70000}, {"port": -1}, {"port": "22"},
		{"auth": "vault-password"}, {"auth": ""},
		{"principal": ""}, {"principal": "a,b"}, {"role": "../../sys"}, {"role": "a/b"},
		{"bastion": "missing"}, {"bastion": "web"},
		{"host_key": "nonsense"}, {"host_key": "ssh-ed25519 AAAA\nevil"},
		{"ProxyCommand": "evil"},
	}
	for _, change := range bad {
		if _, err := Parse("uat", doc(t, change)); err == nil {
			t.Errorf("accepted %v", change)
		}
	}
	for _, raw := range []string{`{"version":2,"servers":{}}`, `{"version":1,"servers":{"a b":{}}}`, `{"version":1}{}`, `[]`, ``} {
		if _, err := Parse("uat", []byte(raw)); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}
