package cli

import (
	"context"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/webfinger"
	"yardr.dev/yardr/internal/yardkey"
	"yardr.dev/yardr/internal/yards"
)

// peerLinked is what yardr peer link came to.
type peerLinked struct {
	Address string `json:"address"`
	Name    string `json:"name"`
	Key     string `json:"key"`
	URL     string `json:"url"`
	// Added says this run added the peer.
	Added bool `json:"added"`
	// State is what the other yard answered (yards.LinkLinked, LinkAsked);
	// "" where it was not asked, for Run or Invite.
	State string `json:"state,omitempty"`
	// From is this yard's own address, which the other was asked with.
	From string `json:"from,omitempty"`
	// Run is the command an operator approves on a card, where whoever ran
	// this may not add a peer: nothing was added and nothing sent.
	Run string `json:"run,omitempty"`
	// Invite is this yard's own, for the other operator, where this yard is
	// not findable and so has no address to ask from.
	Invite string `json:"invite,omitempty"`
}

func (a *app) peerLinkCmd() *cobra.Command {
	var name string
	cmd := &cobra.Command{
		Use: "link <address>", Short: "Link another yard by its address, and ask it to link back", Args: cobra.ExactArgs(1),
		Long: `Links the yard found at <address>, such as https://my.yardr.dev/ada/laptop, with
no code and no invite. The other yard's operator turned that address on (yardr
edge findable on, there). This yard looks it up, over https, and reads what an
invite holds: the yard's name, its two public keys and where it is called. It
adds the peer from that, under the last part of the address or --name, and pins
both keys. A link made this way is called at a public address only.

Then it asks the other yard to link back, naming this yard's own address. The
other yard looks that up in turn and tells its yardmaster, and its operator runs
the same command there, with this yard's address. The answer is asked until they
have, and linked once both yards have the other. Running it again on a peer
only asks again.

The link carries nothing until yardr peer allow says what, on each yard.

Whoever answers for the address decides which keys are read. To be sure of
them, compare both whole keys, key and enc in yardr peer show <name> here, with
the two that yardr peer key prints on the other yard. yardr peer verify <name>
is the quick check for a mistake.

Only the operator adds a peer. For anyone else the command adds nothing, sends
nothing and prints the peer add line to propose on a run card (yardr bead ask
<bead> - with that line after R: on stdin); once it is approved, run this again. A yard that is not
findable has no address to ask from: it adds the peer, and prints its own invite
for the other operator.`,
		Example: `  yardr peer link https://my.yardr.dev/ada/laptop
  yardr peer link https://my.yardr.dev/ada/laptop --name ada`,
		RunE: func(c *cobra.Command, args []string) error {
			ctx := c.Context()
			st, err := a.store(ctx)
			if err != nil {
				return err
			}
			cfg, err := a.config()
			if err != nil {
				return err
			}
			res, err := a.peerLink(ctx, cfg, st, args[0], name)
			if err != nil {
				return err
			}
			return a.out(c.OutOrStdout(), res, func(w io.Writer) { res.print(w, yardrAt(cfg.Home)) })
		},
	}
	cmd.Flags().StringVar(&name, "name", "", "this yard's name for the peer (default: the last part of the address)")
	return cmd
}

// peerLink looks address up, adds the yard there as a peer where it is none
// yet and the caller may, and asks it to link this yard. The keys are the
// lookup's: a peer already under the signing key is only asked, and a name
// that is a peer with another key is refused, since the address then answers
// with a key this yard did not pin.
func (a *app) peerLink(ctx context.Context, cfg *config.Config, st store.API, address, name string) (*peerLinked, error) {
	settings, err := st.Settings(ctx)
	if err != nil {
		return nil, err
	}
	edge, connected, err := edgeOf(settings)
	if err != nil {
		return nil, err
	}
	inv, err := webfinger.Client{Edge: edge.URL}.Lookup(ctx, address)
	if err != nil {
		return nil, err
	}
	if name == "" {
		name = inv.Name
	}
	ps, err := st.Peers(ctx)
	if err != nil {
		return nil, err
	}
	var have bool
	for _, p := range ps {
		if p.Key == inv.Key {
			name, have = p.Name, true
		}
	}
	for _, p := range ps {
		if p.Name == name && p.Key != inv.Key {
			return nil, fmt.Errorf("peer %s has the key %s, and %s answers with the key %s, which this yard did not pin: nothing was added or sent. "+
				"If it is another yard, give it a name of its own with --name; if it is the same yard with a new key, its operator says so, and %s peer rm %s comes first",
				name, p.Key, address, inv.Key, yardrAt(cfg.Home), name)
		}
	}
	res := &peerLinked{Address: address, Name: name, Key: inv.Key, URL: inv.URL}
	if !have {
		// Asked before the write that asks it again, so that a caller who
		// may not add a peer is told what to propose.
		if err := st.May(ctx, a.who(), store.ActAddPeer, store.Object{Kind: store.KindPeer, Name: name, Ask: store.Askable}); err != nil {
			res.Run = "peer add " + name + " " + inv.String()
			return res, nil
		}
		if _, err := st.AddPeer(ctx, store.Peer{Name: name, Key: inv.Key, Enc: inv.Enc, URL: inv.URL, Public: inv.Public, Calls: inv.Name}, a.who()); err != nil {
			return nil, err
		}
		res.Added = true
	}
	if !connected || !edge.Findable {
		url := ""
		if connected {
			url = edge.URL + "/peers/" + edge.HandleName()
		}
		own, err := invite(ctx, cfg, st, url)
		if err != nil {
			return nil, err
		}
		res.Invite = own.String()
		return res, nil
	}
	key, _, err := yardkey.Ensure(cfg.PeerKey())
	if err != nil {
		return nil, err
	}
	caller := &yards.Caller{Key: key}
	res.From = findableAddress(edge)
	res.State, err = caller.AskLink(ctx, store.Peer{Name: name, Key: inv.Key, URL: inv.URL, Public: inv.Public}, res.From)
	if err != nil {
		added := ""
		if res.Added {
			added = fmt.Sprintf("peer %s is added here, and ", name)
		}
		return nil, fmt.Errorf("%sasking it to link back failed: %w. Run %s peer link %s again to ask again", added, err, yardrAt(cfg.Home), address)
	}
	return res, nil
}

func (r *peerLinked) print(w io.Writer, yardr string) {
	fmt.Fprintf(w, "looked up %s: signing key %s, called at %s\n", r.Address, r.Key, r.URL)
	if r.Run != "" {
		fmt.Fprintf(w, "only the operator adds a peer, so nothing was added and nothing sent. Propose this line on a run card (%s bead ask <bead> - with it after R: on stdin):\n\n%s\n\nOnce it is approved, run %s peer link %s again to ask %s to link back.\n",
			yardr, r.Run, yardr, r.Address, r.Name)
		return
	}
	if r.Added {
		fmt.Fprintf(w, "peer %s added, with both its keys pinned\n", r.Name)
	} else {
		fmt.Fprintf(w, "peer %s is linked here already, with that key\n", r.Name)
	}
	switch r.State {
	case yards.LinkLinked:
		fmt.Fprintf(w, "linked: %s has this yard as a peer too\n", r.Name)
	case yards.LinkAsked:
		fmt.Fprintf(w, "asked: %s was told. Its operator links this yard there with: yardr peer link %s\n", r.Name, r.From)
	default:
		fmt.Fprintf(w, "this yard is not findable, so %s was not asked: it has no address of this yard's to look up. Give its operator this line, for yardr peer add there:\n\n%s\n\nOr make this yard findable (%s edge findable on, once it is connected to an edge), and run this again.\n",
			r.Name, r.Invite, yardr)
	}
	fmt.Fprintf(w, "the link carries nothing until each yard allows it: %s peer allow %s --send ping --receive ping\n", yardr, r.Name)
}
