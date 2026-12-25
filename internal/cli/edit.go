package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/crypto/ssh"

	"velosh/internal/app"
	"velosh/internal/inventory"
	"velosh/internal/tty"
	"velosh/internal/vault"
)

// serverFlags are shared by add and edit.
type serverFlags struct {
	s         inventory.Server
	importKey string
}

func (f *serverFlags) register(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringVar(&f.s.Host, "host", "", "host name or IP address")
	fl.StringVar(&f.s.User, "user", "", "user name on the server")
	fl.IntVar(&f.s.Port, "port", 22, "SSH port")
	fl.StringVar(&f.s.Auth, "login", "", "login method: password or agent for your own servers;\ncertificate, vault-password, vault-key or agent for shared ones")
	fl.StringVar(&f.s.Bastion, "bastion", "", "name of the server to connect through")
	fl.StringVar(&f.s.KeyFile, "key-file", "", "your private key file, for personal servers with --login agent")
	fl.StringVar(&f.s.HostKey, "host-key", "", "the server's public host key, to skip the first-time question")
	fl.StringVar(&f.s.Principal, "principal", "", "certificate principal the server accepts")
	fl.StringVar(&f.s.Role, "role", "", "Vault SSH role that signs the certificate (default: the environment)")
	fl.StringVar(&f.importKey, "import-key", "", "private key file to store in Vault, for --login vault-key")
}

func addCmd() *cobra.Command {
	var f serverFlags
	var env string
	cmd := &cobra.Command{
		Use:   "add <name>",
		Short: "Add a server, for yourself or for your team",
		Example: "  velosh add nas --host 192.168.1.20 --user admin\n" +
			"  velosh add ec2 --host 203.0.113.7 --user ubuntu --login agent --key-file ~/.ssh/ec2.pem\n" +
			"  velosh add old-db --env uat --host 10.0.2.9 --user root --login vault-password",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s := f.s
			s.Env, s.Name = env, args[0]
			if e, n, ok := strings.Cut(s.Name, "/"); ok {
				if cmd.Flags().Changed("env") && e != env {
					return fmt.Errorf("%s does not match --env %s", args[0], env)
				}
				s.Env, s.Name = e, n
			}
			if !inventory.ValidName(s.Name) || !inventory.ValidName(s.Env) {
				return fmt.Errorf("%q is not a valid server name; use letters, digits, dots, dashes and underscores", args[0])
			}
			a, err := app.Open()
			if err != nil {
				return err
			}
			if s.Env != inventory.Personal && a.LoginErr != nil {
				return a.LoginErr // before asking questions
			}
			for _, q := range []struct {
				label, flag string
				value       *string
			}{{"Host name or IP address", "--host", &s.Host}, {"User name", "--user", &s.User}} {
				if *q.value != "" {
					continue
				}
				if *q.value, err = tty.Ask(q.label+": ", false); err != nil {
					return needFlag(err, q.flag)
				}
				*q.value = strings.TrimSpace(*q.value)
			}
			if s.Auth == "" {
				s.Auth = inventory.Logins(s.Env)[0]
				if s.KeyFile != "" {
					s.Auth = inventory.AuthAgent
				}
				if f.importKey != "" {
					s.Auth = inventory.AuthVaultKey
				}
			}
			if s.Auth == inventory.AuthCertificate && s.Principal == "" {
				if s.Principal, err = tty.Ask("Certificate principal the server accepts: ", false); err != nil {
					return needFlag(err, "--principal")
				}
			}
			if s.KeyFile, err = absKeyFile(s.KeyFile); err != nil {
				return err
			}
			cred, err := credential(s, f.importKey, true)
			if err != nil {
				return err
			}
			if err := a.Add(cmd.Context(), s, cred); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added %s. Connect with: velosh connect %s\n", s.FullName(), s.FullName())
			return nil
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&env, "env", inventory.Personal, "environment to share the server in; without it, only you see the server")
	return cmd
}

func needFlag(err error, flag string) error {
	if errors.Is(err, tty.ErrNoTerminal) {
		return fmt.Errorf("%s is needed", flag)
	}
	return err
}

func absKeyFile(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	if rest, ok := strings.CutPrefix(filepath.ToSlash(p), "~/"); ok {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		p = filepath.Join(home, rest)
	}
	p, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(p); err != nil {
		return "", fmt.Errorf("key file: %w", err)
	}
	return p, nil
}

// credential collects the secret that a login method keeps in Vault. It
// returns nil if there is nothing to store.
func credential(s inventory.Server, importKey string, required bool) (*vault.Credential, error) {
	if importKey != "" && s.Auth != inventory.AuthVaultKey {
		return nil, fmt.Errorf("--import-key is only for --login %s", inventory.AuthVaultKey)
	}
	switch {
	case s.Auth == inventory.AuthVaultPassword && required:
		pw, err := secret(fmt.Sprintf("Password for %s@%s, to store in Vault: ", s.User, s.Host))
		if err != nil {
			return nil, err
		}
		if pw == "" {
			return nil, errors.New("no password entered")
		}
		return &vault.Credential{Password: pw}, nil
	case s.Auth == inventory.AuthVaultKey && importKey != "":
		pem, err := os.ReadFile(importKey)
		if err != nil {
			return nil, err
		}
		cred := vault.Credential{PrivateKey: string(pem)}
		_, err = ssh.ParseRawPrivateKey(pem)
		var locked *ssh.PassphraseMissingError
		if errors.As(err, &locked) {
			if cred.Passphrase, err = secret("Passphrase for " + importKey + ": "); err != nil {
				return nil, err
			}
			_, err = ssh.ParseRawPrivateKeyWithPassphrase(pem, []byte(cred.Passphrase))
		}
		if err != nil {
			return nil, fmt.Errorf("%s is not a usable private key: %w", importKey, err)
		}
		return &cred, nil
	case s.Auth == inventory.AuthVaultKey && required:
		return nil, errors.New("--import-key is needed for this login method")
	}
	return nil, nil
}

func editCmd() *cobra.Command {
	var f serverFlags
	var newPassword bool
	cmd := &cobra.Command{
		Use:   "edit <server>",
		Short: "Change a server",
		Example: "  velosh edit nas --host 192.168.1.30\n" +
			"  velosh edit uat/old-db --new-password",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			fields := []struct {
				flag  string
				apply func(s *inventory.Server)
			}{
				{"host", func(s *inventory.Server) { s.Host = f.s.Host }},
				{"user", func(s *inventory.Server) { s.User = f.s.User }},
				{"port", func(s *inventory.Server) { s.Port = f.s.Port }},
				{"login", func(s *inventory.Server) {
					if s.Auth != f.s.Auth { // these belong to the old method
						s.Role, s.Principal, s.KeyFile = "", "", ""
					}
					s.Auth = f.s.Auth
				}},
				{"bastion", func(s *inventory.Server) { s.Bastion = f.s.Bastion }},
				{"key-file", func(s *inventory.Server) { s.KeyFile = f.s.KeyFile }},
				{"host-key", func(s *inventory.Server) { s.HostKey = f.s.HostKey }},
				{"principal", func(s *inventory.Server) { s.Principal = f.s.Principal }},
				{"role", func(s *inventory.Server) { s.Role = f.s.Role }},
			}
			if !newPassword && f.importKey == "" && !slices.ContainsFunc(fields, func(x struct {
				flag  string
				apply func(s *inventory.Server)
			}) bool {
				return changed(x.flag)
			}) {
				return errors.New("say what to change, for example --host 10.0.0.5; see: velosh edit --help")
			}
			var err error
			if f.s.KeyFile, err = absKeyFile(f.s.KeyFile); err != nil {
				return err
			}
			update := func(s *inventory.Server) {
				for _, x := range fields {
					if changed(x.flag) {
						x.apply(s)
					}
				}
			}
			a, err := app.Open()
			if err != nil {
				return err
			}
			before, err := a.Get(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			after := before
			update(&after)
			if newPassword && after.Auth != inventory.AuthVaultPassword {
				return fmt.Errorf("--new-password is for passwords stored in Vault; for a saved personal password use: velosh forget %s", before.FullName())
			}
			cred, err := credential(after, f.importKey, newPassword || after.Auth != before.Auth)
			if err != nil {
				return err
			}
			if err := a.Edit(cmd.Context(), before.Env, before.Name, cred, update); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Changed %s.\n", before.FullName())
			return nil
		},
	}
	f.register(cmd)
	cmd.Flags().BoolVar(&newPassword, "new-password", false, "ask for a new password to store in Vault")
	return cmd
}

func removeCmd() *cobra.Command {
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove <server>",
		Short: "Remove a server and its saved password",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := app.Open()
			if err != nil {
				return err
			}
			s, err := a.Get(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if !yes {
				q := "Remove " + s.FullName() + "?"
				if s.Env != inventory.Personal {
					q = "Remove " + s.FullName() + " for everyone who uses it?"
				}
				answer, err := tty.Ask(q+" [y/N] ", false)
				if err != nil {
					return needFlag(err, "--yes")
				}
				if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
					fmt.Fprintln(cmd.OutOrStdout(), "Nothing was removed.")
					return nil
				}
			}
			if err := a.Remove(cmd.Context(), s); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Removed %s.\n", s.FullName())
			return nil
		},
	}
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	return cmd
}

func forgetCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "forget <server>",
		Short: "Delete the saved password of a personal server",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := app.Open()
			if err != nil {
				return err
			}
			s, err := a.Get(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if s.Auth != inventory.AuthPassword {
				return fmt.Errorf("velosh saves no password for %s", s.FullName())
			}
			if err := a.Forget(s); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted the saved password for %s.\n", s.FullName())
			return nil
		},
	}
}
