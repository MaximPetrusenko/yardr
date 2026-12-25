// The page link row of the run-ask list (runList): a link that shows one
// published page to whoever holds its address, for a person who uses no
// terminal. Its address waits for the edge, so the approval is carried out by
// the yard's server after its write (carry.go), which makes the link as the
// approver and shows them the address on a code card (internal/preview,
// CarryPageLink). The address is in no card, note, answer or event.
package store

import (
	"context"
	"fmt"
	"strconv"
)

const pageLinkUse = "yardr page link <id> [--version <n>] [--for <days>]"

func init() {
	runList = append(runList, runCommand{
		words:       []string{"page", "link"},
		use:         pageLinkUse,
		description: "Make a link that shows a page to anyone who has its address",
		parse:       parsePageLink,
		check:       checkPageLink,
		card:        (*wtx).pageLinkCard,
		stale:       (*wtx).pageLinkStale,
		weigh:       pageLinkWeight,
		run:         runPageLink,
	})
}

// IsPageLinkCarry says whether argv is a page link's carrying out.
func IsPageLinkCarry(argv []string) bool {
	return len(argv) >= 3 && argv[0] == "page" && argv[1] == "link"
}

// pageLinkArgv is the one stored form of a page link command, which leaves out
// what it would have anyway; PageLinkOf reads it back.
func pageLinkArgv(page string, version, days int) []string {
	argv := []string{"page", "link", page}
	if version != 0 {
		argv = append(argv, "--version", strconv.Itoa(version))
	}
	if days != PageLinkDays {
		argv = append(argv, "--for", strconv.Itoa(days))
	}
	return argv
}

// PageLinkOf is the page, the version (0 for the current one) and the days of
// a parsed page link.
func PageLinkOf(argv []string) (page string, version, days int) {
	page, days = argv[2], PageLinkDays
	for i := 3; i+1 < len(argv); i += 2 {
		n, _ := strconv.Atoi(argv[i+1])
		if argv[i] == "--version" {
			version = n
		} else {
			days = n
		}
	}
	return page, version, days
}

func parsePageLink(rest []string) ([]string, error) {
	args, values, err := runWords(pageLinkUse, "page link", rest, map[string]bool{"--version": true, "--for": true})
	if err != nil {
		return nil, err
	}
	if len(args) != 1 {
		return nil, fmt.Errorf("--run takes %s: one page, not %d words", pageLinkUse, len(args))
	}
	version, days := 0, PageLinkDays
	for flag, into := range map[string]*int{"--version": &version, "--for": &days} {
		switch given := values[flag]; len(given) {
		case 0:
		case 1:
			if *into, err = strconv.Atoi(given[0]); err != nil || *into < 1 {
				return nil, fmt.Errorf("--run takes %s: %s is a number from 1, not %q", pageLinkUse, flag, given[0])
			}
		default:
			return nil, fmt.Errorf("--run takes %s: %s once, not %d times", pageLinkUse, flag, len(given))
		}
	}
	return pageLinkArgv(args[0], version, days)[2:], nil
}

func checkPageLink(ctx context.Context, w *wtx, argv []string, actor string) error {
	row, err := w.loadBead(argv[2])
	if err != nil {
		return err
	}
	if err := w.may(ctx, actor, ActLinkPage, Object{Kind: KindBead, Name: row.ID, Whose: row.Originator}); err != nil {
		return &OperatorOnlyError{msg: err.Error(), ask: Askable}
	}
	return nil
}

// pageLinkCard is the card of page link <id>: the page by id and title, what
// the link shows, the day it ends, and who can read it. Asking and approving
// are refused where the yard has no edge, which alone gives a link its address.
func (w *wtx) pageLinkCard(argv []string, asking bool) (AskRun, error) {
	page, version, days := PageLinkOf(argv)
	row, vers, err := w.linkable(page, version, days)
	if err != nil {
		return AskRun{}, err
	}
	if _, connected, err := EdgeOf(map[string]string{EdgeSetting: w.settingValue(EdgeSetting)}); err != nil {
		return AskRun{}, err
	} else if !connected {
		return AskRun{}, fmt.Errorf("this yard is connected to no edge, which gives a link its address: connect it first (yardr edge connect)")
	}
	shows := "It follows the current version: whatever is published on the page later is shown too."
	if version > 0 {
		shows = fmt.Sprintf("It shows version %d alone, whatever is published on the page later.", version)
	}
	var files []string
	for _, v := range vers {
		for _, f := range v.Files {
			files = append(files, f.Hash)
		}
	}
	return AskRun{
		Argv: argv,
		Does: []string{
			fmt.Sprintf("makes a link to page %s, %q.", row.ID, OneLine(row.Title)),
			shows,
			fmt.Sprintf("It ends %s after its approval: on %s, if that is today.", countNoun(days, "day"), now().AddDate(0, 0, days).Local().Format("2 Jan 2006")),
			"Anyone who has the address can read the page until then, with no account, and can keep a copy.",
			"Taking it back with the page alone ends every link to it; the answer to this card names the link's id, which ends that one.",
			"The address is shown once, to whoever approves, on a card of its own. The edge writes it to no log; Cloudflare, in front of the edge, sees it whole, and its analytics show the path to whoever may read the zone.",
		},
		Back: runCommandLine([]string{"page", "unlink", row.ID}),
		Seen: map[string]string{"page " + row.ID: seen(row.Title, row.Originator, len(vers), files)},
	}, nil
}

// pageLinkStale refuses the approval of a card whose page changed. Where only
// the day it names differs, the approval carries on: the days run from it.
func (w *wtx) pageLinkStale(seq uint64, was, now AskRun) error {
	if !sameMap(was.Seen, now.Seen) {
		return fmt.Errorf("ask %d was written when page %s had another title, originator or versions: it changed since. %s", seq, was.Argv[2], nothingRan)
	}
	return nil
}

func pageLinkWeight(_ *wtx, run AskRun) ([]AskWeight, error) {
	return []AskWeight{weighs(WeightOutside, fmt.Sprintf("page %s is shown to anyone who has the link's address", run.Argv[2]))}, nil
}

func runPageLink(context.Context, *wtx, []string, string, *approvedOn) (string, error) {
	return CarryPending, nil
}
