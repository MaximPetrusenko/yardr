package cli

import (
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
)

func (a *app) rememberCmd() *cobra.Command {
	var m store.NewMemory
	var expires string
	cmd := &cobra.Command{
		Use:   "remember <title|->",
		Short: "Keep a piece of knowledge as a memory (listed by title in primes)",
		Example: `  yardr remember - -b - --expires 7d < freeze.md
  yardr remember - --scope all < screenshots.md
  yardr remember - -b - --replaces mem-3kq9 < backup.md`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			// A title quotes code as readily as a body, and inside double quotes the shell
			// runs it, so - reads either from stdin, once: with both, the first line is the title.
			if m.Title, m.Body, err = stdinTitleBody(c, args[0], m.Body); err != nil {
				return err
			}
			if args[0] == "-" && strings.TrimSpace(m.Title) == "" {
				return fmt.Errorf("nothing to remember: stdin gave no title (with -b - as well, the title is its first line)")
			}
			if m.Scope == "" {
				m.Scope = "all"
				if r := a.yardrenv("CREW"); r != "" {
					m.Scope = "crew:" + r
				}
			}
			if expires != "" {
				d, err := parseDays(expires)
				if err != nil {
					return err
				}
				t := time.Now().Add(d)
				m.Expires = &t
			}
			b, err := st.Remember(c.Context(), m, a.who())
			if err != nil {
				return err
			}
			if err := a.out(c.OutOrStdout(), b, func(w io.Writer) { fmt.Fprintln(w, b.ID) }); err != nil {
				return err
			}
			// Read each named memory back so an older server that dropped
			// NewMemory.Replaces is caught instead of silently leaving the old
			// memory open, and report whether each was closed here or earlier.
			wantReason := "replaced by " + b.ID
			var stillOpen []string
			for _, ref := range m.Replaces {
				old, err := st.GetBead(c.Context(), ref)
				if err != nil {
					return fmt.Errorf("created %s, but could not verify replacement of %s: %w", b.ID, ref, err)
				}
				switch {
				case old.Status != "closed":
					stillOpen = append(stillOpen, old.ID)
				case old.CloseReason != nil && *old.CloseReason == wantReason:
					fmt.Fprintf(c.ErrOrStderr(), "closed %s: %s\n", old.ID, wantReason)
				default:
					fmt.Fprintf(c.ErrOrStderr(), "%s was already closed\n", old.ID)
				}
			}
			if len(stillOpen) > 0 {
				return fmt.Errorf("created %s, but %s stayed open (the server may predate --replaces); close it with yardr bead close",
					b.ID, strings.Join(stillOpen, ", "))
			}
			return nil
		},
	}
	cmd.Flags().StringVarP(&m.Body, "body", "b", "", "the memory (- reads stdin; with the title - too, the lines after the first)")
	cmd.Flags().StringVar(&m.Scope, "scope", "", "all, or crew:<name> (default: your crew member, else all)")
	cmd.Flags().StringVar(&expires, "expires", "", "retire it after this long: 7d, 12h")
	cmd.Flags().StringSliceVar(&m.Replaces, "replaces", nil, "memory this one replaces (repeatable; closes it as replaced by the new memory and adds a replaces edge)")
	return cmd
}
