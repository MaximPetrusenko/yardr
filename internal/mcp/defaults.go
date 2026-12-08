package mcp

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"yardr.dev/yardr/internal/store"
)

// A question may name a default and a time: unanswered by then, the yard takes
// that choice and the agent that asked goes on with what it takes. It waits for
// no one while the yard will, which the store says through the row's default
// (store.DefaultAsked), so the tools need no rule of their own: what_waits_for_me
// does not count it among the questions waiting for the person, and tells it
// under them as one the yard will take; what_is_happening leaves it out of what
// waits.

// waitsText is what_waits_for_me's words: the questions that wait for the person,
// counted, each in its own words, and under them the ones the yard will take the
// default of, one line each.
func waitsText(waits, takes []string) string {
	var b strings.Builder
	if len(waits) == 0 {
		b.WriteString("Nothing is waiting for you.")
	} else {
		fmt.Fprintf(&b, "%s waiting for you:", countWords(len(waits), "question"))
		for _, w := range waits {
			b.WriteString("\n\n" + w)
		}
	}
	if len(takes) > 0 {
		fmt.Fprintf(&b, "\n\n%d will take their default:", len(takes))
		for _, line := range takes {
			b.WriteString("\n- " + line)
		}
	}
	return b.String()
}

// defaultLine is the line of a question the yard will take the default of:
// which question it is, what the yard takes and when, "takes 2 · After Friday"
// as the web and the terminal say it. It adds the default and its time to the
// question's object q in the structured part.
func defaultLine(open store.OpenAsk, card *store.BeadAsk, q map[string]any, now time.Time) string {
	q["default"], q["default_at"] = open.Default, open.DefaultAt.UTC().Format(time.RFC3339)
	nums := make([]string, len(open.Default))
	for i, n := range open.Default {
		nums[i] = strconv.Itoa(n)
	}
	takes := strings.Join(nums, ", ")
	if card != nil {
		var labels []string
		for _, n := range open.Default {
			if n >= 1 && n <= len(card.Options) {
				labels = append(labels, store.OneLine(card.Options[n-1].Label))
			}
		}
		if len(labels) > 0 {
			takes += " · " + strings.Join(labels, "; ")
		}
	}
	return fmt.Sprintf("Question %d, on %q: takes %s, if nobody answers by %s", open.Ask, q["title"], takes, when(*open.DefaultAt, now))
}
