// Package vault talks to HashiCorp Vault or OpenBao, which share one API.
package vault

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/hashicorp/vault/api"

	"velosh/internal/config"
)

// MaxSession is the longest a login is used, even if Vault allows more.
const MaxSession = 8 * time.Hour

var (
	// ErrDenied means Vault refused the request.
	ErrDenied = errors.New("vault refused the request")
	// ErrNotFound means the path holds nothing.
	ErrNotFound = errors.New("not found in vault")
	// ErrUnreachable means no answer came back from Vault.
	ErrUnreachable = errors.New("can't reach Vault")
	// ErrBadLogin means the username or password was wrong.
	ErrBadLogin = errors.New("Vault did not accept that username and password")
)

// Session is a logged-in token. It is stored in the keychain as JSON.
type Session struct {
	Token   string    `json:"token"`
	User    string    `json:"user"`
	Expires time.Time `json:"expires"`
}

// Client is a Vault connection using at most one token.
type Client struct {
	api *api.Client
	cfg config.Config
}

// New returns a client. token may be empty before login.
func New(cfg config.Config, token string) (*Client, error) {
	if err := config.CheckAddress(cfg.Address); err != nil {
		return nil, err
	}
	ac := api.DefaultConfig() // reads VAULT_CACERT and similar
	if ac.Error != nil {
		return nil, ac.Error
	}
	ac.Address = cfg.Address
	ac.Timeout = 15 * time.Second
	ac.MaxRetries = 1
	c, err := api.NewClient(ac)
	if err != nil {
		return nil, err
	}
	c.SetToken(token)
	if cfg.Namespace != "" {
		c.SetNamespace(cfg.Namespace)
	}
	return &Client{api: c, cfg: cfg}, nil
}

func (c *Client) wrap(err error) error {
	if err == nil {
		return nil
	}
	var re *api.ResponseError
	if !errors.As(err, &re) {
		if errors.Is(err, context.Canceled) {
			return err
		}
		return fmt.Errorf("%w at %s: %w", ErrUnreachable, c.cfg.Address, err)
	}
	switch re.StatusCode {
	case http.StatusForbidden:
		return ErrDenied
	case http.StatusNotFound:
		return ErrNotFound
	case http.StatusServiceUnavailable:
		return fmt.Errorf("Vault at %s is sealed or unavailable", c.cfg.Address)
	}
	return fmt.Errorf("vault error %d: %s", re.StatusCode, strings.Join(re.Errors, "; "))
}

// Login exchanges a username and password for a session of at most MaxSession.
func (c *Client) Login(ctx context.Context, user, password string) (Session, error) {
	if user == "" || strings.ContainsAny(user, "/?#%\\") {
		return Session{}, fmt.Errorf("invalid username %q", user)
	}
	start := time.Now()
	sec, err := c.api.Logical().WriteWithContext(ctx, "auth/"+c.cfg.AuthMount+"/login/"+user,
		map[string]any{"password": password})
	if err != nil {
		var re *api.ResponseError
		if errors.As(err, &re) && (re.StatusCode == http.StatusBadRequest || re.StatusCode == http.StatusForbidden) {
			return Session{}, ErrBadLogin
		}
		return Session{}, c.wrap(err)
	}
	if sec == nil || sec.Auth == nil || sec.Auth.ClientToken == "" {
		return Session{}, errors.New("Vault did not return a login token; multi-factor login is not supported yet")
	}
	ttl := time.Duration(sec.Auth.LeaseDuration) * time.Second
	if ttl <= 0 || ttl > MaxSession {
		ttl = MaxSession
	}
	c.api.SetToken(sec.Auth.ClientToken)
	return Session{Token: sec.Auth.ClientToken, User: user, Expires: start.Add(ttl)}, nil
}

// Check confirms the token is still valid.
func (c *Client) Check(ctx context.Context) error {
	_, err := c.api.Auth().Token().LookupSelfWithContext(ctx)
	return c.wrap(err)
}

// Revoke ends the session in Vault.
func (c *Client) Revoke(ctx context.Context) error {
	return c.wrap(c.api.Auth().Token().RevokeSelfWithContext(ctx, ""))
}

// Environments lists environment names, including ones the user cannot read.
func (c *Client) Environments(ctx context.Context) ([]string, error) {
	sec, err := c.api.Logical().ListWithContext(ctx, c.cfg.KVMount+"/metadata/"+c.cfg.Prefix+"/inventory")
	if err != nil {
		return nil, c.wrap(err)
	}
	if sec == nil {
		return nil, ErrNotFound
	}
	keys, _ := sec.Data["keys"].([]any)
	var out []string
	for _, k := range keys {
		if s, ok := k.(string); ok && !strings.HasSuffix(s, "/") {
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out, nil
}

// Inventory returns one environment's raw server list.
func (c *Client) Inventory(ctx context.Context, env string) ([]byte, error) {
	sec, err := c.api.Logical().ReadWithContext(ctx, c.cfg.KVMount+"/data/"+c.cfg.Prefix+"/inventory/"+env)
	if err != nil {
		return nil, c.wrap(err)
	}
	if sec == nil || sec.Data["data"] == nil {
		return nil, ErrNotFound
	}
	return json.Marshal(sec.Data["data"])
}

// SignKey asks Vault to sign an SSH public key and returns the certificate.
func (c *Client) SignKey(ctx context.Context, role, principal, publicKey string) (string, error) {
	sec, err := c.api.Logical().WriteWithContext(ctx, c.cfg.SSHMount+"/sign/"+role, map[string]any{
		"public_key":       publicKey,
		"valid_principals": principal,
		"cert_type":        "user",
	})
	if err != nil {
		return "", c.wrap(err)
	}
	if sec == nil {
		return "", ErrNotFound
	}
	signed, _ := sec.Data["signed_key"].(string)
	if signed == "" {
		return "", errors.New("Vault returned no certificate")
	}
	return signed, nil
}
