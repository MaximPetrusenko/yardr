package cli

import (
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/preview"
	"yardr.dev/yardr/internal/store"
)

const linkDay = "2 Jan 2006"

func (a *app) pageLinkCmd() *cobra.Command {
	var version, days int
	cmd := &cobra.Command{
		Use:   "link <id> [--version <n>] [--for <days>]",
		Short: "Make a link that shows a page to anyone who has its address",
		Long: fmt.Sprintf(`Makes a link that shows one published page to whoever has its address, with no
account and no sign-in, and prints the address. It is shown this once: the yard
keeps only a hash of it. The page's originator or an operator makes one, never
an agent; an agent proposes it on a card, whose approval shows the address to
the person who approves.

A link follows the page's current version: whatever is published there later is
shown too. Give --version for a page that will change.

It stands for %d days, or --for 1 to %d. yardr page links lists the links that
stand, and yardr page unlink takes them back. What a reader copied while the
link stood stays theirs.

The address comes from the edge the yard is connected to (yardr edge connect),
which the command waits for. Where the edge gives none, no link is made. The
edge writes the address to no log; Cloudflare, in front of the edge, sees it
whole, and its analytics show the path to whoever may read the zone.`, store.PageLinkDays, store.MaxPageLinkDays),
		Example: `  yardr page link yd-ab12
  yardr page link yd-ab12 --version 2 --for 14`,
		Args: func(c *cobra.Command, args []string) error {
			if c.Flags().Changed("version") && version < 1 {
				return fmt.Errorf("--version is a version of the page, from 1, not %d", version)
			}
			return cobra.ExactArgs(1)(c, args)
		},
		RunE: func(c *cobra.Command, args []string) error {
			ctx := c.Context()
			st, err := a.store(ctx)
			if err != nil {
				return err
			}
			link, address, err := preview.MakePageLink(ctx, st, args[0], version, days, a.who())
			if err != nil {
				return err
			}
			out := struct {
				*store.PageLink
				Address string `json:"address"`
			}{link, address}
			return a.out(c.OutOrStdout(), out, func(w io.Writer) {
				of := "page " + link.Page
				if link.Version > 0 {
					of = fmt.Sprintf("version %d of page %s", link.Version, link.Page)
				}
				fmt.Fprintln(w, address)
				fmt.Fprintf(w, "Anyone who has this address can read %s until %s, and can keep a copy.\n", of, link.Expires.Local().Format(linkDay))
				fmt.Fprintf(w, "It is shown this once. Take it back with: yardr page unlink %s %s\n", link.Page, link.ID)
			})
		},
	}
	cmd.Flags().IntVar(&version, "version", 0, "the version the link shows (default: the current one, whichever that is when it is opened)")
	cmd.Flags().IntVar(&days, "for", store.PageLinkDays, fmt.Sprintf("the days the link stands, 1 to %d", store.MaxPageLinkDays))
	return cmd
}

func (a *app) pageLinksCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "links [<id>]",
		Short: "List the links that stand, of one page or of every page",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			page := ""
			if len(args) == 1 {
				page = args[0]
			}
			links, err := st.PageLinks(c.Context(), page)
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), links, func(w io.Writer) {
				if len(links) == 0 {
					fmt.Fprintln(w, "no links")
					return
				}
				tw := tabwriter.NewWriter(w, 0, 2, 2, ' ', 0)
				for _, l := range links {
					shows := "current version"
					if l.Version > 0 {
						shows = fmt.Sprintf("version %d", l.Version)
					}
					fmt.Fprintf(tw, "%s\t%s\t%s\tby %s\tuntil %s\n", l.ID, l.Page, shows, store.OneLine(l.By), l.Expires.Local().Format("2006-01-02 15:04"))
				}
				_ = tw.Flush()
			})
		},
	}
}

func (a *app) pageUnlinkCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "unlink <id> [<link id>]",
		Short: "Take back one link to a page, or all of them",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			st, err := a.store(c.Context())
			if err != nil {
				return err
			}
			link := ""
			if len(args) == 2 {
				if link = args[1]; link == "" {
					return fmt.Errorf("the link's id is empty: yardr page links %s lists them, and yardr page unlink %s takes every one back", args[0], args[0])
				}
			}
			ended, err := st.UnlinkPage(c.Context(), args[0], link, a.who())
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), ended, func(w io.Writer) {
				for _, l := range ended {
					fmt.Fprintf(w, "link %s to page %s is taken back\n", l.ID, l.Page)
				}
			})
		},
	}
}
