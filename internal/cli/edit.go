package cli

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/cheatdroit/zapssh/internal/app"
	"github.com/cheatdroit/zapssh/internal/inventory"
	"github.com/cheatdroit/zapssh/internal/vault"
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
		Example: "  zapssh add nas --host 192.168.1.20 --user admin\n" +
			"  zapssh add ec2 --host 203.0.113.7 --user ubuntu --login agent --key-file ~/.ssh/ec2.pem\n" +
			"  zapssh add old-db --env uat --host 10.0.2.9 --user root --login vault-password",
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
			if err := inventory.CheckName(s.Env, s.Name); err != nil {
				return err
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
				if *q.value, err = askOrFlag(q.label+": ", q.flag); err != nil {
					return err
				}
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
				if s.Principal, err = askOrFlag("Certificate principal the server accepts: ", "--principal"); err != nil {
					return err
				}
			}
			if s.KeyFile, err = app.KeyFilePath(s.KeyFile); err != nil {
				return err
			}
			cred, err := f.credential(cmd, s, true)
			if err != nil {
				return err
			}
			if err := a.Add(cmd.Context(), s, cred); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Added %s. Connect with: zapssh connect %s\n", s.FullName(), s.FullName())
			return nil
		},
	}
	f.register(cmd)
	cmd.Flags().StringVar(&env, "env", inventory.Personal, "environment to share the server in; without it, only you see the server")
	return cmd
}

// credential asks for the secret that s's login method keeps in Vault.
func (f *serverFlags) credential(cmd *cobra.Command, s inventory.Server, required bool) (*vault.Credential, error) {
	if f.importKey != "" && s.Auth != inventory.AuthVaultKey {
		return nil, fmt.Errorf("--import-key is only for --login %s", inventory.AuthVaultKey)
	}
	in := newInput(cmd)
	cred, err := app.NewCredential(s, app.CredentialInput{
		Password: func() (string, error) {
			return in.secret(fmt.Sprintf("Password for %s@%s, to store in Vault: ", s.User, s.Host))
		},
		KeyFile:    f.importKey,
		Passphrase: func() (string, error) { return in.secret("Passphrase for " + f.importKey + ": ") },
	}, required)
	if errors.Is(err, app.ErrNeedKeyFile) {
		return nil, fmt.Errorf("%w: --import-key", err)
	}
	return cred, err
}

// setters copy one flag each into an entry, in the order they must be applied.
var setters = []struct {
	flag string
	set  func(to *inventory.Server, from inventory.Server)
}{
	{"host", func(to *inventory.Server, from inventory.Server) { to.Host = from.Host }},
	{"user", func(to *inventory.Server, from inventory.Server) { to.User = from.User }},
	{"port", func(to *inventory.Server, from inventory.Server) { to.Port = from.Port }},
	{"login", func(to *inventory.Server, from inventory.Server) { to.SetAuth(from.Auth) }},
	{"bastion", func(to *inventory.Server, from inventory.Server) { to.Bastion = from.Bastion }},
	{"key-file", func(to *inventory.Server, from inventory.Server) { to.KeyFile = from.KeyFile }},
	{"host-key", func(to *inventory.Server, from inventory.Server) { to.HostKey = from.HostKey }},
	{"principal", func(to *inventory.Server, from inventory.Server) { to.Principal = from.Principal }},
	{"role", func(to *inventory.Server, from inventory.Server) { to.Role = from.Role }},
}

// apply changes only what was given on the command line.
func (f *serverFlags) apply(cmd *cobra.Command, s *inventory.Server) {
	for _, x := range setters {
		if cmd.Flags().Changed(x.flag) {
			x.set(s, f.s)
		}
	}
}

func editCmd() *cobra.Command {
	var f serverFlags
	var newPassword bool
	cmd := &cobra.Command{
		Use:   "edit <server>",
		Short: "Change a server",
		Example: "  zapssh edit nas --host 192.168.1.30\n" +
			"  zapssh edit uat/old-db --new-password",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().NFlag() == 0 {
				return errors.New("say what to change, for example --host 10.0.0.5; see: zapssh edit --help")
			}
			var err error
			if f.s.KeyFile, err = app.KeyFilePath(f.s.KeyFile); err != nil {
				return err
			}
			update := func(s *inventory.Server) { f.apply(cmd, s) }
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
				return fmt.Errorf("--new-password is for passwords stored in Vault; for a saved personal password use: zapssh forget %s", before.FullName())
			}
			cred, err := f.credential(cmd, after, newPassword || after.Auth != before.Auth)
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
				answer, err := askOrFlag(app.RemoveQuestion(s)+" [y/N] ", "--yes")
				if err != nil {
					return err
				}
				if a := strings.ToLower(answer); a != "y" && a != "yes" {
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
				return fmt.Errorf("zapssh saves no password for %s", s.FullName())
			}
			if err := a.Forget(s); err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Deleted the saved password for %s.\n", s.FullName())
			return nil
		},
	}
}
