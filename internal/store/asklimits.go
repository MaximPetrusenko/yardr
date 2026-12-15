package store

import (
	"fmt"
	"slices"
	"time"
)

// limited reports whether the option says how far a pick of it goes (yardr
// bead ask --uses, --until).
func (o AskOption) limited() bool { return o.Uses != 0 || !o.Until.IsZero() }

// limitTime carries the date, since a card is read on another day.
func limitTime(t time.Time) string { return t.Local().Format("Mon 2 Jan 15:04") }

// askLimitsShape refuses a limit the ask cannot keep, and writes each into its
// option's consequence, so that every card draws it, as it draws You decide.
func askLimitsShape(ask *Ask) error {
	at, options := now(), slices.Clone(ask.Options) // the caller's are not written on
	for i, o := range options {
		switch {
		case !o.limited():
			continue
		case ask.Several || len(ask.Move) > 0:
			return fmt.Errorf("--uses and --until take no --several and no --move: several picks have no one limit, and a move carries itself out")
		case o.Uses < 0:
			return fmt.Errorf("option %d: --uses takes a count of at least 1, not %d", i+1, o.Uses)
		case !o.Until.IsZero() && !o.Until.After(at):
			return fmt.Errorf("option %d: --until %s has passed", i+1, limitTime(o.Until))
		case o.Until.After(at.Add(MaxTimerAhead)):
			return fmt.Errorf("option %d: --until %s is more than %s ahead", i+1, limitTime(o.Until), Span(MaxTimerAhead))
		case slices.Contains(ask.Default, i+1):
			return fmt.Errorf("--default %d names an option with a limit: the yard never gives a limited yes by itself", i+1)
		}
		words := "good"
		if o.Uses == 1 {
			words += " once"
		} else if o.Uses > 1 {
			words += fmt.Sprintf(" for %d uses", o.Uses)
		}
		if !o.Until.IsZero() {
			words += " until " + limitTime(o.Until)
		}
		options[i].Consequence += " (" + words + ")"
	}
	ask.Options = options
	return nil
}

// RefusedOptionEnded is a pick of an option whose time had passed when it arrived.
const RefusedOptionEnded = "option_ended"

// askEnded refuses a pick of an option whose time has passed at the time at.
func askEnded(ask Ask, ans Answer, at time.Time) (string, error) {
	if n := ans.Option; n > 0 && n <= len(ask.Options) {
		if until := ask.Options[n-1].Until; !until.IsZero() && !at.Before(until) {
			return RefusedOptionEnded, fmt.Errorf("ask %d: option %d was good until %s and that time has passed, so the pick is not recorded", ans.Ask, n, limitTime(until))
		}
	}
	return "", nil
}
