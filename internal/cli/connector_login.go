package cli

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

func (a *app) connectorLoginCmd() *cobra.Command {
	var account string
	cmd := &cobra.Command{
		Use: "login <connector> [--account <address>]", Args: cobra.ExactArgs(1),
		Short: "Show the terminal steps or lead a connector's sign-in over JSON lines",
		Long: `With --json, run the connector's login program. Show the person each
open_url page and answer each input with a secret ask (yardr bead ask
--secret-login with the login reference) or one JSON line on stdin
({"input":"..."}). Keep stdin open until done names the account. Closing
it stops the login. The program gets the services of every source in the
yard that names the same program.

Without --json, name that card and show what to run in a terminal.
A connector yardr carries can sign in before it is applied. Apply any other
connector first.`,
		Example: `  yardr connector login acme
  yardr connector login acme --account ada@example.com --json`,
		RunE: func(c *cobra.Command, args []string) error {
			return a.connectorLogin(c.Context(), c.OutOrStdout(), args[0], account, packs.FS)
		},
	}
	cmd.Flags().StringVar(&account, "account", "", "the account to sign in as, given to the program as YARDR_LOGIN_ACCOUNT")
	return cmd
}

func (a *app) connectorLogin(ctx context.Context, out io.Writer, name, account string, embedded fs.FS) error {
	st, err := a.store(ctx)
	if err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	srcs, err := st.Sources(ctx)
	if err != nil {
		return err
	}
	yard := make(map[string]*source.Declaration, len(srcs))
	for _, src := range srcs {
		d, err := src.Declaration()
		if err != nil {
			return err
		}
		yard[src.Name] = d
	}
	targets, packFile, err := loginSources(ctx, st, name, yard, embedded)
	if err != nil {
		return err
	}
	var steps *source.CredentialLogin
	var login *pack.Declared
	for i, target := range targets {
		d := target.Declaration
		if steps == nil && d.Credential != nil {
			steps = d.Credential.Login
		}
		if login == nil && d.LoginRecipe != nil {
			login = &targets[i]
		}
	}
	if login == nil {
		hint := "follow the terminal steps in yardr connector show " + shellQuote(name)
		if steps != nil {
			hint = "in a terminal run " + strings.Join(steps.Run, ", then ") + ". " + steps.Paste
		}
		msg := fmt.Sprintf("connector %s has no login recipe: %s", name, hint)
		if a.json {
			return fmt.Errorf("%s", msg)
		}
		fmt.Fprintln(out, printable(msg))
		return nil
	}
	d := login.Declaration
	r := d.LoginRecipe
	p := loginProgram{name: name, recipe: r, program: r.Argv[0], env: d.CommandEnv(""),
		path: (source.Command{Argv: r.Argv}).Program(cfg.Home, d.Name),
		args: loginServices(r.Argv[0], yard, targets)}
	if account != "" {
		p.env = append(p.env, config.Env("LOGIN_ACCOUNT", account)...)
	}
	if !a.json {
		if packFile != nil {
			fmt.Fprintf(out, "Apply the connector first with yardr connector apply %s.\n", shellQuote(name))
		}
		var words []string
		if account != "" {
			words = append(words, "YARDR_LOGIN_ACCOUNT="+shellQuote(account))
		}
		for _, word := range append([]string{p.path}, p.args...) {
			words = append(words, shellQuote(word))
		}
		fmt.Fprintf(out, "Ask the yardmaster to lead this sign-in: it runs yardr connector login %s --json and asks for what the page shows on a card (--secret-login).\nOr in a terminal run\n  %s\n", printable(shellQuote(name)), printable(strings.Join(words, " ")))
		return nil
	}
	if err := st.May(ctx, a.who(), store.ActWaitLogin, store.Object{Kind: store.KindYard}); err != nil {
		return err
	}
	if packFile != nil {
		data, err := packFile.ReadFile(path.Join(path.Dir(login.File), p.program))
		if err != nil {
			return err
		}
		p.path, err = source.WriteInstallProgram(data)
		if err != nil {
			return err
		}
		defer os.Remove(p.path)
	}
	return p.lead(ctx, a.stdin, out, "", st)
}

// loginSources takes an applied connector from the yard. Reading its
// directory or URL again could give a different program or different
// prompts from the ones the operator approved. Before application only
// the binary's own connectors have a known copy to run.
func loginSources(ctx context.Context, st store.API, name string, yard map[string]*source.Declaration, embedded fs.FS) ([]pack.Declared, *pack.Pack, error) {
	records, err := st.Packs(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, rec := range records {
		if rec.Pack != name || !isConnector(rec) {
			continue
		}
		var targets []pack.Declared
		for _, obj := range rec.Objects {
			if obj.Kind != "source" {
				continue
			}
			d := yard[obj.Name]
			if d == nil {
				return nil, nil, fmt.Errorf("connector %s is missing source %s: apply the connector again", name, obj.Name)
			}
			targets = append(targets, pack.Declared{Name: obj.Name, Declaration: d})
		}
		return targets, nil, nil
	}
	sub, err := fs.Sub(embedded, name)
	if err != nil || path.Base(name) != name {
		return nil, nil, fmt.Errorf("give a connector name: apply the connector first")
	}
	p, err := pack.Load(sub, packs.Embedded)
	if err != nil {
		return nil, nil, fmt.Errorf("no applied connector %q and cannot read it from yardr: %w", name, err)
	}
	if p.Kind != pack.KindSource {
		return nil, nil, fmt.Errorf("%s is a %s, not a connector", name, p.Noun())
	}
	return p.Declared, p, nil
}

// A new login can replace one shared by several sources. Include the
// connector being signed in even when it has yet to be applied.
func loginServices(program string, yard map[string]*source.Declaration, targets []pack.Declared) []string {
	var decls []*source.Declaration
	for _, d := range yard {
		decls = append(decls, d)
	}
	for _, target := range targets {
		decls = append(decls, target.Declaration)
	}
	slices.SortStableFunc(decls, func(a, b *source.Declaration) int { return strings.Compare(a.Name, b.Name) })
	var args []string
	seen := map[string]bool{}
	for _, d := range decls {
		if r := d.LoginRecipe; r != nil && r.Argv[0] == program {
			for _, word := range r.Argv[1:] {
				if !seen[word] {
					args = append(args, word)
					seen[word] = true
				}
			}
		}
	}
	return args
}
