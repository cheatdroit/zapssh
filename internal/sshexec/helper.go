package sshexec

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/cheatdroit/zapssh/internal/inventory"
)

// While a password login runs, ssh starts zapssh again for two things: to ask
// a question (SSH_ASKPASS), and to report a successful login (LocalCommand).
// That second process only passes a message to the first over a private socket.
const (
	envHelper    = "ZAPSSH_HELPER"     // socket of the running zapssh
	envSelf      = "ZAPSSH_SELF"       // path of the zapssh program
	envAgent     = "ZAPSSH_AGENT"      // agent holding this connection's keys
	envUserAgent = "ZAPSSH_USER_AGENT" // the user's own agent
	connectedArg = "--zapssh-connected"
)

type question struct {
	Connected bool   `json:"connected,omitempty"`
	Prompt    string `json:"prompt,omitempty"`
}

type reply struct {
	OK     bool   `json:"ok"`
	Answer string `json:"answer,omitempty"`
}

// HelperMain handles the case where ssh started this process. It must be
// called first in main; done is false for a normal start.
func HelperMain() (code int, done bool) {
	socket := os.Getenv(envHelper)
	if socket == "" {
		return 0, false
	}
	q := question{Prompt: strings.Join(os.Args[1:], " ")}
	if q.Prompt == connectedArg {
		q = question{Connected: true}
	}
	c, err := dial(socket)
	if err != nil {
		return 1, true
	}
	defer c.Close()
	var r reply
	if json.NewEncoder(c).Encode(q) != nil || json.NewDecoder(c).Decode(&r) != nil || !r.OK {
		return 1, true
	}
	if !q.Connected {
		fmt.Println(r.Answer)
	}
	return 0, true
}

// helper answers those messages.
type helper struct {
	hops []Hop
	o    *Options
	stop func() // ends ssh

	mu        sync.Mutex
	asked     []inventory.Server // password prompts seen, in order
	connected bool
}

func (h *helper) serve(l net.Listener) {
	for {
		c, err := l.Accept()
		if err != nil {
			return
		}
		go func() {
			defer c.Close()
			var q question
			if json.NewDecoder(bufio.NewReader(c)).Decode(&q) != nil {
				return
			}
			_ = json.NewEncoder(c).Encode(h.handle(q))
		}()
	}
}

func (h *helper) handle(q question) reply {
	if q.Connected {
		h.mu.Lock()
		h.connected = true
		h.mu.Unlock()
		if h.o.Connected != nil {
			h.o.Connected()
		}
		if h.o.Terminal != nil {
			h.o.Terminal.Connected() // after Connected, which saves the password
		}
		return reply{OK: true}
	}
	for _, hop := range h.hops {
		if !usesPassword(hop.Server) || !isPasswordPrompt(q.Prompt, hop.Server) {
			continue
		}
		h.mu.Lock()
		for _, s := range h.asked {
			if s == hop.Server {
				// One try per connection: repeating a wrong password
				// could lock the account.
				h.mu.Unlock()
				return h.abort()
			}
		}
		h.asked = append(h.asked, hop.Server)
		h.mu.Unlock()
		pw, err := h.o.Password(hop.Server)
		if err != nil {
			return h.abort()
		}
		return reply{OK: true, Answer: pw}
	}
	// Anything else, such as an unknown host key, is for the user to answer.
	if h.o.Ask == nil {
		return reply{}
	}
	visible := strings.Contains(q.Prompt, "yes/no") || strings.HasPrefix(q.Prompt, "Please type 'yes'")
	answer, err := h.o.Ask(q.Prompt, !visible)
	return reply{OK: err == nil, Answer: answer}
}

// abort ends ssh instead of refusing to answer, because ssh would then send
// an empty password and the server would count a failed login.
func (h *helper) abort() reply {
	h.stop()
	// Answering at once could still reach ssh. Do not wait for its exit
	// instead: that can itself wait for this helper to close its output.
	time.Sleep(500 * time.Millisecond)
	return reply{}
}

// promptName is how ssh refers to a server in its password prompts.
func promptName(s inventory.Server) string {
	if s.HostKey != "" {
		return s.FullName() // set as HostKeyAlias
	}
	return strings.ToLower(s.Host)
}

// isPasswordPrompt matches ssh's own prompt exactly. For keyboard-interactive
// ssh adds the "(user@host)" part, so a server cannot name a different one.
func isPasswordPrompt(prompt string, s inventory.Server) bool {
	who := s.User + "@" + promptName(s)
	prompt = strings.TrimSpace(prompt)
	return prompt == who+"'s password:" || strings.EqualFold(prompt, "("+who+") Password:")
}

func usesPassword(s inventory.Server) bool {
	return s.Auth == inventory.AuthPassword || s.Auth == inventory.AuthVaultPassword
}
