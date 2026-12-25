// The log lines of the calls on cards that the listener refused a device, so
// that why an answer did not go through can still be read afterwards.
package rpc

import (
	"encoding/json"
	"strconv"
	"strings"
)

const cardRefused = "a device's call on a card was refused"

// logRefusedCard logs that the call name with the arguments body was refused, for
// a call that names an ask: the method, the ask's number and a reason from a
// fixed list. The refusal's sentence may quote the card, and body may hold a
// secret, so neither is logged.
func (u *UserServer) logRefusedCard(name string, body []byte, why string) {
	var a struct {
		Ask uint64
		Req struct{ ID string } // ActCard's, which names an ask as ask:<bead>:<n>
	}
	// What does not read is left zero, and a call that names no ask logs nothing.
	_ = json.Unmarshal(body, &a)
	// The other cards' ids hold no ask, and a preview's may end in digits.
	if name == "ActCard" {
		card, ok := strings.CutPrefix(a.Req.ID, "ask:")
		if ok && a.Ask == 0 {
			a.Ask, _ = strconv.ParseUint(card[strings.LastIndex(card, ":")+1:], 10, 64)
		}
	}
	if a.Ask != 0 {
		u.log.Info(cardRefused, "method", name, "ask", a.Ask, "reason", why)
	}
}

// logRefusedUnread is logRefusedCard for a call refused before its body is
// read (operatorInTheClear), so with no ask to name. Of the calls judged there
// only an approval and a giving answer a card; the rest, a read of the groups
// list for one, log nothing.
func (u *UserServer) logRefusedUnread(name, why string) {
	if name == "ApproveAsk" || name == "GiveSecret" {
		u.log.Info(cardRefused, "method", name, "reason", why)
	}
}
