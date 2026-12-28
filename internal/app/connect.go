package app

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/keychain"
	"github.com/cheatdroit/zapssh/internal/sshexec"
	"github.com/cheatdroit/zapssh/internal/tty"
)

// passwordTries is how often a rejected personal password is asked for again.
const passwordTries = 3

// kernelPasswordLife applies where Linux has no lasting keychain.
const kernelPasswordLife = 8 * time.Hour

// Outcome is how a connection ended. Notes are for the user.
type Outcome struct {
	Code  int
	Notes []string
}

// Failed reports whether the user should see why a connection ended, given
// Connect's result. It is false after an ordinary end, or if they stopped it.
func (o Outcome) Failed(err error) bool {
	if err != nil {
		return !errors.Is(err, context.Canceled)
	}
	return o.Code == 255
}

// Connect opens a session. o supplies the command and streams; everything
// else is filled in here.
func (a *App) Connect(ctx context.Context, name string, o sshexec.Options) (Outcome, error) {
	// The fast path: a connection verified a moment ago is still open.
	if r, _, err := a.known(name); err == nil {
		if o.SharePath = a.reusePath(r); o.SharePath != "" {
			if res, ok, err := sshexec.Reuse(ctx, o); ok || err != nil {
				return Outcome{Code: res.Code}, err
			}
		}
	}
	r, logins, err := a.prepare(ctx, name)
	if err != nil {
		return Outcome{}, err
	}
	o.Target = sshexec.Hop{Server: r.target, Key: logins[0].key}
	if r.bastion != nil {
		o.Bastion = &sshexec.Hop{Server: *r.bastion, Key: logins[1].key}
	}
	ask, cancelAsk := a.ask, tty.Cancel
	if o.Terminal != nil {
		ask, cancelAsk = o.Terminal.Ask, o.Terminal.CancelAsk
	}
	p := &passwords{ask: ask, typed: map[string]string{}, retype: map[string]bool{}, vault: map[string]string{}}
	for i, s := range []*inventory.Server{&r.target, r.bastion} {
		if s != nil && s.Auth == inventory.AuthVaultPassword {
			p.vault[s.FullName()] = logins[i].password
		}
	}
	o.SharePath = a.reusePath(r)
	o.Password, o.Connected = p.get, p.save
	o.Ask = ask

	for try := 1; ; try++ {
		res, err := sshexec.Run(ctx, o)
		p.mu.Lock()
		waiting, failed := p.waiting, p.failed
		p.mu.Unlock()
		cancelAsk() // ssh may have ended while a question was open
		if err != nil {
			return Outcome{}, err
		}
		out := Outcome{Code: res.Code}
		if len(res.Asked) > 0 && res.Connected {
			p.save() // in case ssh could not report the login itself
		}
		p.mu.Lock()
		out.Notes = p.notes
		p.mu.Unlock()
		if res.Code != 255 {
			return out, nil
		}
		if o.SharePath != "" && r.bastion != nil && !res.Connected {
			// ssh hides the bastion's messages when a connection is shared.
			out.Notes = append(out.Notes, fmt.Sprintf(`if it only said "Connection closed", the bastion %s refused the login or could not be reached.`, r.bastion.FullName()))
		}
		if len(res.Asked) == 0 {
			if r.target.Auth == inventory.AuthCertificate {
				out.Notes = append(out.Notes, `ssh failed. If it said "Permission denied", Vault issued a certificate but the server refused it: check the server's trusted CA and principals.`)
			}
			return out, nil
		}
		if res.Connected {
			return out, nil // the session was lost later on
		}
		if res.Interrupted {
			return Outcome{Code: 130}, nil
		}
		if failed != nil {
			return Outcome{Code: 130}, failed
		}
		if waiting {
			return out, errors.New("the server closed the connection while waiting for the password")
		}
		// The last server that asked is the one that did not let us in.
		last := res.Asked[len(res.Asked)-1]
		if last.Auth == inventory.AuthVaultPassword {
			out.Notes = append(out.Notes, fmt.Sprintf("could not log in to %s. If it said \"Permission denied\", the password stored in Vault is out of date.", last.FullName()))
			return out, nil
		}
		if try == passwordTries {
			return out, nil
		}
		p.reject(last)
	}
}

// passwords finds personal passwords and remembers typed ones until the login
// is known to have worked.
type passwords struct {
	ask   func(prompt string, hide bool) (string, error)
	vault map[string]string

	mu     sync.Mutex
	typed  map[string]string // by server name
	owner  []inventory.Server
	retype map[string]bool // the saved password was refused
	notes  []string
	failed error

	waiting bool // for the user to type
}

func (p *passwords) get(s inventory.Server) (string, error) {
	if s.Auth == inventory.AuthVaultPassword {
		return p.vault[s.FullName()], nil
	}
	p.mu.Lock()
	typed, again := p.typed[s.FullName()], p.retype[s.FullName()]
	p.mu.Unlock()
	if typed != "" {
		return typed, nil // accepted earlier; another hop was refused
	}
	if !again {
		if pw, err := keychain.Get(passwordKey(s)); err == nil {
			return pw, nil
		}
	}
	prompt := fmt.Sprintf("Password for %s@%s (%s): ", s.User, s.Host, s.FullName())
	if again {
		prompt = "That password was not accepted.\n" + prompt
	}
	p.mu.Lock()
	p.waiting = true
	p.mu.Unlock()
	pw, err := p.ask(prompt, true)
	p.mu.Lock()
	p.waiting = false
	p.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	if errors.Is(err, tty.ErrNoTerminal) {
		err = fmt.Errorf("no working password is saved for %s; connect once from a terminal to save it", s.FullName())
	} else if err == nil && pw == "" {
		err = errors.New("no password entered")
	}
	if err != nil {
		p.failed = err
		return "", err
	}
	p.typed[s.FullName()] = pw
	p.owner = append(p.owner, s)
	return pw, nil
}

func (p *passwords) reject(s inventory.Server) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.typed, s.FullName())
	p.retype[s.FullName()] = true
}

// save stores typed passwords. It runs only after a successful login, so a
// mistyped password is never saved.
func (p *passwords) save() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, s := range p.owner {
		pw, ok := p.typed[s.FullName()]
		if !ok {
			continue
		}
		delete(p.typed, s.FullName())
		lasting, err := keychain.Set(passwordKey(s), pw, kernelPasswordLife)
		switch {
		case err != nil:
			p.notes = append(p.notes, fmt.Sprintf("could not save the password for %s: %v", s.FullName(), err))
		case lasting:
			p.notes = append(p.notes, fmt.Sprintf("password for %s saved; you won't be asked again. To delete it: zapssh forget %s", s.FullName(), s.FullName()))
		default:
			p.notes = append(p.notes, fmt.Sprintf("password for %s remembered for 8 hours or until restart, because this system has no keychain", s.FullName()))
		}
	}
}
