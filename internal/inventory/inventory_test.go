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
		{"auth": "password"}, {"auth": "nonsense"}, {"auth": ""},
		{"auth": "vault-password"}, // still has a principal
		{"key_file": "/x"}, {"auth": "agent", "principal": "", "key_file": "/x"},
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

func TestPersonal(t *testing.T) {
	personal := func(change map[string]any) error {
		change["principal"] = ""
		_, err := Parse(Personal, doc(t, change))
		return err
	}
	for _, ok := range []map[string]any{{"auth": "password"}, {"auth": "agent"}, {"auth": "agent", "key_file": `C:\keys\a b.pem`}} {
		if err := personal(ok); err != nil {
			t.Errorf("%v: %v", ok, err)
		}
	}
	for _, bad := range []map[string]any{{"auth": "certificate"}, {"auth": "vault-password"}, {"auth": "password", "key_file": "/x"},
		{"auth": "agent", "key_file": "/x\nProxyCommand evil"}, {"auth": "agent", "key_file": `/x" evil`}} {
		if err := personal(bad); err == nil {
			t.Errorf("accepted %v", bad)
		}
	}
}

func TestSetAuth(t *testing.T) {
	s := Server{Auth: AuthCertificate, Principal: "p", Role: "r", Host: "h"}
	s.SetAuth(AuthCertificate)
	if s.Principal != "p" || s.Role != "r" {
		t.Errorf("cleared without a change: %+v", s)
	}
	s.SetAuth(AuthVaultPassword)
	if s != (Server{Auth: AuthVaultPassword, Host: "h"}) {
		t.Errorf("left something behind: %+v", s)
	}
}
