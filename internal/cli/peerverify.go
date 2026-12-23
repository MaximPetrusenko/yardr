package cli

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/yardkey"
)

// This file is yardr peer verify: six digits over the public keys a link holds,
// for the two operators to compare (docs/peers.md, "Checking the pinned
// keys"). The other yard is asked nothing and nothing is recorded: each yard
// computes from what it has stored.

// verifyTag starts what is hashed, so the digits belong to this use of the
// keys and no other.
const verifyTag = "yardr-peer-verify-1"

// verifyDigits is the digits of the link between the yard with the public keys
// a and the one with b, each yard's signing key and then its encryption key,
// as yardr peer key prints them. The yard with the lower signing key, by that
// text, goes first, so that both yards compute the same digits. They are shown
// as a pairing's check is, "123 456".
func verifyDigits(a, b [2]string) string {
	if b[0] < a[0] {
		a, b = b, a
	}
	h := sha256.New()
	for _, v := range []string{verifyTag, a[0], a[1], b[0], b[1]} {
		fmt.Fprintln(h, v)
	}
	n := binary.BigEndian.Uint64(h.Sum(nil)) % 1_000_000
	return fmt.Sprintf("%03d %03d", n/1000, n%1000)
}

func (a *app) peerVerifyCmd() *cobra.Command {
	return &cobra.Command{
		Use: "verify <name>", Short: "Six digits to compare with the other yard's, to check the keys both pinned", Args: cobra.ExactArgs(1),
		Long: `Prints six digits made from the public keys of a link: this yard's two, and the
two it pinned for the peer. The other operator runs yardr peer verify there, with
their own name for this yard, and reads theirs out. Each yard computes the digits
from its own stored link, so the same keys give the same digits on both, and
nothing is sent or recorded.

Different digits mean that the yards pinned different keys, by mistake or because
one is stale: do not trust the link until that is explained. Six digits are about
20 bits, so the same digits do not rule out someone who swapped a key on purpose:
a pairing's check (yardr peer pair) is the stronger one. To be sure, compare both
whole keys: key and enc in yardr peer show <name> here, with the two that yardr
peer key prints on the other yard.

It works for a link made any way. A peer with no encryption key pinned, from
before sealed bodies, is refused.`,
		RunE: func(c *cobra.Command, args []string) error {
			ctx := c.Context()
			st, err := a.store(ctx)
			if err != nil {
				return err
			}
			p, err := st.GetPeer(ctx, args[0])
			if err != nil {
				return err
			}
			if !p.Sealed() {
				return errors.New(store.ReLinkLine(p.Name))
			}
			cfg, err := a.config()
			if err != nil {
				return err
			}
			key, _, err := yardkey.Ensure(cfg.PeerKey())
			if err != nil {
				return err
			}
			enc, err := peerEncPub(cfg)
			if err != nil {
				return err
			}
			digits := verifyDigits([2]string{store.Public(key), enc}, [2]string{p.Key, p.Enc})
			return a.out(c.OutOrStdout(), map[string]any{"peer": p.Name, "digits": digits}, func(w io.Writer) {
				fmt.Fprintln(w, digits)
				fmt.Fprintf(w, "%s should show the same digits, from yardr peer verify <its name for this yard>\n", p.Name)
			})
		},
	}
}
