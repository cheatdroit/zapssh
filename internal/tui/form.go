package tui

import (
	"slices"
	"strconv"
	"strings"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"velosh/internal/inventory"
)

// field is one line of a form: free text, or a choice if options is set.
type field struct {
	id, label string
	hint      string
	input     textinput.Model
	options   func() []string
	choice    string
	fixed     bool
	show      func() bool
}

func (f *field) value() string {
	if f.options != nil {
		return f.choice
	}
	if f.input.EchoMode == textinput.EchoPassword {
		return f.input.Value()
	}
	return strings.TrimSpace(f.input.Value())
}

// form is a single page of fields. Letters, Backspace and arrows only ever
// edit the current field; Tab, Shift+Tab, Up and Down move between fields.
type form struct {
	title  string
	fields []*field
	at     int
	err    string
	busy   bool
}

func text(id, label, value, hint string) *field {
	in := textinput.New()
	in.Prompt = ""
	in.CharLimit = 4096
	in.SetVirtualCursor(false)
	in.SetValue(value)
	return &field{id: id, label: label, hint: hint, input: in}
}

func hidden(id, label, hint string) *field {
	f := text(id, label, "", hint)
	f.input.EchoMode = textinput.EchoPassword
	return f
}

func (f *form) field(id string) *field {
	i := slices.IndexFunc(f.fields, func(x *field) bool { return x.id == id })
	return f.fields[i]
}

func (f *form) get(id string) string { return f.field(id).value() }

func (f *form) visible() []*field {
	var out []*field
	for _, x := range f.fields {
		if x.show == nil || x.show() {
			out = append(out, x)
		}
	}
	return out
}

func (f *form) current() *field {
	v := f.visible()
	f.at = max(0, min(f.at, len(v)-1))
	return v[f.at]
}

func (f *form) focus() {
	for _, x := range f.fields {
		x.input.Blur()
	}
	f.current().input.Focus()
}

func (f *form) move(by int) {
	v := f.visible()
	for range v {
		f.at = (f.at + by + len(v)) % len(v)
		if !v[f.at].fixed {
			break
		}
	}
	f.focus()
}

// update handles a key and reports whether the form should be submitted.
func (f *form) update(msg tea.Msg) (submit bool, cmd tea.Cmd) {
	cur := f.current()
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "tab", "down":
			f.move(1)
			return false, nil
		case "shift+tab", "up":
			f.move(-1)
			return false, nil
		case "ctrl+s":
			return true, nil
		case "enter":
			v := f.visible()
			if f.at == len(v)-1 {
				return true, nil
			}
			f.move(1)
			return false, nil
		}
		if cur.options != nil {
			opts := cur.options()
			i := slices.Index(opts, cur.choice)
			switch k.String() {
			case "right", "space":
				cur.choice = opts[(i+1)%len(opts)]
			case "left":
				cur.choice = opts[(max(i, 0)-1+len(opts))%len(opts)]
			}
			return false, nil
		}
	}
	if cur.options != nil || cur.fixed {
		return false, nil
	}
	cur.input, cmd = cur.input.Update(msg)
	return false, cmd
}

func serverForm(s inventory.Server, editing bool) *form {
	f := &form{title: "Add a server"}
	port := ""
	if s.Port != 0 {
		port = strconv.Itoa(s.Port)
	}
	if s.Env == "" {
		s.Env = inventory.Personal
	}
	is := func(methods ...string) func() bool {
		return func() bool { return slices.Contains(methods, f.get("login")) }
	}
	env := text("env", "Environment", s.Env, "personal = only on this computer; any other name is shared through Vault")
	name := text("name", "Name", s.Name, "a short name, such as web-01")
	login := text("login", "Login", "", "Left/Right to change")
	login.choice = s.Auth
	login.options = func() []string { return inventory.Logins(env.value()) }
	secretHint := "stored in Vault"
	if editing {
		f.title = "Edit " + s.FullName()
		name.fixed, env.fixed = true, true
		secretHint = "stored in Vault; leave empty to keep the current one"
	}
	password := hidden("password", "Password", secretHint)
	password.show = is(inventory.AuthVaultPassword)
	keyfile := text("keyfile", "Key file", s.KeyFile, "optional, such as ~/.ssh/server.pem")
	keyfile.show = is(inventory.AuthAgent)
	if s.Env != inventory.Personal {
		keyfile.show = func() bool { return false }
	} else if !editing {
		keyfile.show = func() bool { return is(inventory.AuthAgent)() && env.value() == inventory.Personal }
	}
	importKey := text("import", "Private key", "", "path of a key file; "+secretHint)
	importKey.show = is(inventory.AuthVaultKey)
	phrase := hidden("passphrase", "Passphrase", "only if that key file has one")
	phrase.show = is(inventory.AuthVaultKey)
	principal := text("principal", "Principal", s.Principal, "the certificate name the server accepts")
	principal.show = is(inventory.AuthCertificate)
	f.fields = []*field{name, text("host", "Host", s.Host, "host name or IP address"), text("user", "User", s.User, "user name on the server"),
		text("port", "Port", port, "22 if empty"), env, login, principal, password, keyfile, importKey, phrase,
		text("bastion", "Bastion", s.Bastion, "optional: name of the server to connect through")}
	f.settle()
	if editing {
		f.at = 1
	}
	f.focus()
	return f
}

// settle keeps the login method valid when the environment changes.
func (f *form) settle() {
	for _, x := range f.fields {
		if x.options != nil {
			if opts := x.options(); !slices.Contains(opts, x.choice) {
				x.choice = opts[0]
			}
		}
	}
}

// server copies the form's values into an entry, leaving other fields alone.
func (f *form) server(s *inventory.Server) {
	if auth := f.get("login"); s.Auth != auth {
		s.Auth, s.Role = auth, ""
	}
	s.Host, s.User, s.Bastion = f.get("host"), f.get("user"), f.get("bastion")
	s.Port = 0
	if p := f.get("port"); p != "" {
		var err error
		if s.Port, err = strconv.Atoi(p); err != nil || s.Port == 0 {
			s.Port = -1 // refused by the inventory's own check
		}
	}
	s.Principal, s.KeyFile = "", ""
	switch s.Auth {
	case inventory.AuthCertificate:
		s.Principal = f.get("principal")
	case inventory.AuthAgent:
		if s.Env == inventory.Personal {
			s.KeyFile = f.get("keyfile")
		}
	}
}

func loginForm(address, user string) *form {
	f := &form{title: "Log in to Vault", fields: []*field{
		text("address", "Vault address", address, "such as https://vault.example.com:8200"),
		text("user", "Username", user, ""),
		hidden("password", "Password", ""),
	}}
	for f.at < 2 && f.current().value() != "" {
		f.at++
	}
	f.focus()
	return f
}
