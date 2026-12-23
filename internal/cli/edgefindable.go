package cli

import (
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/edgelink"
	"yardr.dev/yardr/internal/store"
)

// findableAddress is a yard's address at its edge, which the edge answers a
// stranger's lookup for while the yard is findable.
func findableAddress(e store.Edge) string { return e.URL + "/" + e.Handle + "/" + e.Name }

func (a *app) edgeFindableCmd() *cobra.Command {
	return &cobra.Command{
		Use: "findable <on|off>", Short: "Let whoever has this yard's address at the edge read its peer URL and keys, or stop",
		Args: cobra.ExactArgs(1), ValidArgs: []string{"on", "off"},
		Long: `Turns this yard's address at the edge, <url>/<account>/<yard>, on or off as
findable, with no new connect and no code.

While it is on, anyone who has the address can look the yard up at the edge (a
WebFinger lookup, RFC 7033), with no sign-in, and read its peer URL and its
public keys, the ones yardr peer key prints. Off, which is how a yard
connects, the edge answers that address as it answers one that names no yard.

The yard tells the edge by sending its enrolment again, and the edge setting
changes only once the edge has answered with the same account and yard name. A
yard that is not connected has no address. Only the operator changes it.`,
		Example: `  yardr edge findable on
  yardr edge findable off`,
		RunE: func(c *cobra.Command, args []string) error {
			return a.edgeFindable(c, args[0])
		},
	}
}

// edgeFindable tells the edge whether the yard is findable, by sending its
// enrolment again: the edge keeps what the last one presented, and answers a
// yard it knows with its handle and name at once, so nothing is approved and no
// connection is made. The setting records what the edge was told only once it
// has answered as for the yard the setting names, so that an answer that is a
// question, a refusal or another yard's leaves it as it was.
func (a *app) edgeFindable(c *cobra.Command, word string) error {
	on := word == "on"
	if !on && word != "off" {
		return fmt.Errorf("findable is on or off, not %q", word)
	}
	ctx := c.Context()
	st, err := a.store(ctx)
	if err != nil {
		return err
	}
	cfg, err := a.config()
	if err != nil {
		return err
	}
	// Publishing the yard is the operator's to do, as connecting it is.
	if err := st.May(ctx, a.who(), store.ActConnectEdge, store.Object{Kind: store.KindYard}); err != nil {
		return err
	}
	settings, err := st.Settings(ctx)
	if err != nil {
		return err
	}
	e, connected, err := edgeOf(settings)
	if err != nil {
		return err
	}
	if !connected {
		return fmt.Errorf("this yard is not connected to an edge, so it has no address to be found at: run yardr edge connect <url> first, such as %s", productionEdge)
	}
	yard, err := store.Load(cfg.PeerKey())
	if err != nil {
		return fmt.Errorf("this yard's key, which the edge knows it by, is not read: %w", err)
	}
	encPub, err := peerEncPub(cfg)
	if err != nil {
		return err
	}
	client := &edgelink.Client{URL: e.URL, HTTP: a.edgeHTTP}
	en, err := client.Enrol(ctx, e.Key, yard, encPub, e.Name, on)
	if err != nil {
		var refused *edgelink.Refused
		if errors.As(err, &refused) && refused.Status == http.StatusServiceUnavailable {
			return fmt.Errorf("%w: nothing was written, so ask again with yardr edge findable %s", err, word)
		}
		return fmt.Errorf("%w: nothing was written", err)
	}
	if en.Code != "" {
		return fmt.Errorf("the edge no longer knows this yard: it answered with a code to approve and not with the yard's account and name. Nothing was written. Run yardr edge disconnect, then yardr edge connect %s", e.URL)
	}
	if en.Handle != e.Handle || en.Name != e.Name {
		return fmt.Errorf("the edge answered for %q and the edge setting names %q: nothing was written. Run yardr edge disconnect, then yardr edge connect %s, to take the names the edge holds", en.Handle+"/"+en.Name, e.HandleName(), e.URL)
	}
	e.Findable = on
	if err := st.SetSetting(ctx, store.EdgeSetting, e.String(), a.who()); err != nil {
		return fmt.Errorf("the edge was told, and the edge setting is not written (%w): run yardr edge findable %s again", err, word)
	}
	view := viewOf(e, settings)
	return a.out(c.OutOrStdout(), view, func(w io.Writer) {
		if on {
			fmt.Fprintf(w, "findable: %s\nAnyone who has this address can read this yard's peer URL and public keys.\n", view.Address)
			return
		}
		fmt.Fprintf(w, "not findable: the edge answers no lookup of %s\n", findableAddress(e))
	})
}
