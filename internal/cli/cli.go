// Package cli defines the velosh commands.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"velosh/internal/app"
	"velosh/internal/config"
	"velosh/internal/inventory"
	"velosh/internal/sshexec"
	"velosh/internal/tui"
)

// Version is set when a release is built.
var Version = "dev"

// exitCode carries a remote command's exit status out of cobra.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// Main runs velosh and returns the process exit code.
func Main(args []string) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	root := newRoot()
	root.SetArgs(args)
	err := root.ExecuteContext(ctx)
	var code exitCode
	switch {
	case err == nil:
		return 0
	case errors.As(err, &code):
		return int(code)
	case errors.Is(err, context.Canceled):
		return 130
	}
	fmt.Fprintln(os.Stderr, "velosh:", err)
	// ssh uses 255 for its own failures, so scripts can tell them apart
	// from the remote command's exit code.
	return 255
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "velosh",
		Short:         "Fast SSH for teams that keep access in Vault or OpenBao",
		Long:          "Fast SSH for teams that keep access in Vault or OpenBao.\n\nRun velosh without a command to open the interactive list.",
		Version:       Version,
		SilenceUsage:  true,
		SilenceErrors: true,
		Args:          cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !term.IsTerminal(int(os.Stdin.Fd())) || !term.IsTerminal(int(os.Stdout.Fd())) {
				return cmd.Help()
			}
			return tui.Run(cmd.Context())
		},
	}
	root.AddCommand(loginCmd(), logoutCmd(), statusCmd(), listCmd(), connectCmd(),
		addCmd(), editCmd(), removeCmd(), forgetCmd())
	return root
}

func loginCmd() *cobra.Command {
	var address, username string
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in to Vault or OpenBao for up to 8 hours",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			in := bufio.NewReader(cmd.InOrStdin())
			if address != "" {
				cfg.Address = config.CleanAddress(address)
			}
			if cfg.Address == "" {
				if cfg.Address, err = ask(in, "Vault address: "); err != nil {
					return err
				}
				cfg.Address = config.CleanAddress(cfg.Address)
			}
			if err := config.CheckAddress(cfg.Address); err != nil {
				return err
			}
			if username != "" {
				cfg.Username = username
			} else {
				prompt := "Username: "
				if cfg.Username != "" {
					prompt = fmt.Sprintf("Username [%s]: ", cfg.Username)
				}
				answer, err := ask(in, prompt)
				if err != nil {
					return err
				}
				if answer != "" {
					cfg.Username = answer
				}
			}
			password, err := askPassword(in, "Password: ")
			if err != nil {
				return err
			}
			s, err := app.Login(cmd.Context(), cfg, password)
			if err != nil {
				return err
			}
			fmt.Fprintf(cmd.OutOrStdout(), "Logged in to %s as %s for %s.\n", cfg.Address, s.User, left(s.Expires))
			// Fetch the list now so the first list and connect are instant.
			// The login itself worked, so a problem here is only reported.
			a, err := app.Open()
			if err == nil {
				var l app.List
				if l, err = a.Servers(cmd.Context(), true); err == nil {
					printWarnings(cmd, l)
					fmt.Fprintf(cmd.OutOrStdout(), "Servers you can use: %d. See them with: velosh list\n", len(l.Servers))
				}
			}
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), "velosh: warning:", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&address, "address", "", "Vault address, such as https://vault.example.com:8200")
	cmd.Flags().StringVarP(&username, "username", "u", "", "Vault username")
	return cmd
}

func ask(in *bufio.Reader, prompt string) (string, error) {
	fmt.Fprint(os.Stderr, prompt)
	line, err := in.ReadString('\n')
	if err != nil && (line == "" || !errors.Is(err, io.EOF)) {
		return "", errors.New("no answer given")
	}
	return strings.TrimSpace(line), nil
}

// askPassword hides typing on a terminal and otherwise reads one line.
func askPassword(in *bufio.Reader, prompt string) (string, error) {
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) {
		line, err := in.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", err
		}
		return strings.TrimRight(line, "\r\n"), nil
	}
	// Ctrl+C while typing would otherwise leave the terminal hiding input.
	old, err := term.GetState(fd)
	if err != nil {
		return "", err
	}
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	type answer struct {
		b   []byte
		err error
	}
	got := make(chan answer, 1)
	fmt.Fprint(os.Stderr, prompt)
	go func() {
		b, err := term.ReadPassword(fd)
		got <- answer{b, err}
	}()
	select {
	case <-interrupt:
		_ = term.Restore(fd, old)
		fmt.Fprintln(os.Stderr)
		return "", context.Canceled
	case a := <-got:
		fmt.Fprintln(os.Stderr)
		return string(a.b), a.err
	}
}

// secret asks for one secret, from the terminal or standard input.
func secret(prompt string) (string, error) {
	return askPassword(bufio.NewReader(os.Stdin), prompt)
}

func logoutCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "End the login here and in Vault",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			a, err := app.Open()
			if err != nil {
				return err
			}
			if errors.Is(a.LoginErr, app.ErrNotLoggedIn) || errors.Is(a.LoginErr, app.ErrExpired) {
				fmt.Fprintln(cmd.OutOrStdout(), "You are already logged out.")
				return nil
			}
			if err := a.Logout(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintln(cmd.OutOrStdout(), "Logged out.")
			return nil
		},
	}
}

func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "status",
		Short: "Show the Vault login and SSH version",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if v, err := sshexec.Version(); err != nil {
				fmt.Fprintln(out, "SSH:    ", err)
			} else {
				fmt.Fprintln(out, "SSH:    ", v)
			}
			a, err := app.Open()
			if err != nil {
				return err
			}
			if a.Config.Address == "" {
				fmt.Fprintln(out, "Vault:   not used; to use your team's servers: velosh login")
				return nil
			}
			fmt.Fprintln(out, "Vault:  ", a.Config.Address)
			if err := a.Check(cmd.Context()); err != nil {
				return err
			}
			fmt.Fprintln(out, "User:   ", a.Session.User)
			if !a.Session.Expires.IsZero() {
				fmt.Fprintln(out, "Expires: in", left(a.Session.Expires))
			}
			return nil
		},
	}
}

func left(t time.Time) string {
	d := time.Until(t).Round(time.Minute)
	if d < time.Minute {
		return "less than a minute"
	}
	return fmt.Sprintf("%dh %02dm", int(d.Hours()), int(d.Minutes())%60)
}

func listCmd() *cobra.Command {
	var asJSON, refresh bool
	cmd := &cobra.Command{
		Use:   "list [text]",
		Short: "List or search the servers you may use",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			a, err := app.Open()
			if err != nil {
				return err
			}
			l, err := a.Servers(cmd.Context(), refresh)
			if err != nil {
				return err
			}
			printWarnings(cmd, l)
			list := l.Servers
			if len(args) == 1 {
				list = filter(list, args[0])
			}
			if asJSON {
				return printJSON(cmd.OutOrStdout(), list)
			}
			if len(list) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), "No servers found.")
				return nil
			}
			w := tabwriter.NewWriter(cmd.OutOrStdout(), 0, 0, 3, ' ', 0)
			fmt.Fprintln(w, "SERVER\tADDRESS\tUSER\tLOGIN\tBASTION")
			for _, s := range list {
				fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", s.FullName(), sshexec.Address(s), s.User, s.Auth, s.Bastion)
			}
			return w.Flush()
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "print JSON for scripts")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "ask Vault now instead of using a copy up to 5 minutes old")
	return cmd
}

func printWarnings(cmd *cobra.Command, l app.List) {
	for _, w := range l.Warnings {
		fmt.Fprintln(cmd.ErrOrStderr(), "velosh: warning:", w)
	}
}

func filter(list []inventory.Server, text string) []inventory.Server {
	text = strings.ToLower(text)
	var out []inventory.Server
	for _, s := range list {
		if strings.Contains(strings.ToLower(s.FullName()+" "+s.Host+" "+s.User), text) {
			out = append(out, s)
		}
	}
	return out
}

func printJSON(w io.Writer, list []inventory.Server) error {
	type row struct {
		Name        string `json:"name"`
		Environment string `json:"environment"`
		inventory.Server
	}
	rows := make([]row, 0, len(list))
	for _, s := range list {
		rows = append(rows, row{Name: s.Name, Environment: s.Env, Server: s})
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}

func connectCmd() *cobra.Command {
	var tty bool
	cmd := &cobra.Command{
		Use:   "connect <server> [-- command]",
		Short: "Open an SSH session or run a command",
		Example: "  velosh connect production/web-01\n" +
			"  velosh connect web-01 -- uptime",
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 1 && cmd.ArgsLenAtDash() != 1 {
				return errors.New("put -- before the remote command: velosh connect <server> -- <command>")
			}
			a, err := app.Open()
			if err != nil {
				return err
			}
			res, err := a.Connect(cmd.Context(), args[0], sshexec.Options{
				Command: args[1:], ForceTTY: tty,
				Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr,
			})
			for _, n := range res.Notes {
				fmt.Fprintln(cmd.ErrOrStderr(), "velosh:", n)
			}
			if err != nil {
				return err
			}
			if res.Code != 0 {
				return exitCode(res.Code)
			}
			return nil
		},
	}
	cmd.Flags().BoolVarP(&tty, "tty", "t", false, "give the remote command a terminal")
	return cmd
}
