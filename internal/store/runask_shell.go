package store

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

// ShellCardsSetting says the yardmaster may file a shell card; off unset, it never rides a card (settingAsk: Alone).
const ShellCardsSetting = "shell_cards"

// askedShell checks a shell card after askedGeneral's guards of who asks whom. A shell defeats a check of
// a line's text, so the card says so (design yardr-dstz 3.7). A third word, joined by NUL, is a control character; so is anything the card's drawing drops (a bidi mark, bad UTF-8), which would run unseen.
func (w *wtx) askedShell(run AskRun) (*AskRun, error) {
	if w.settingValue(ShellCardsSetting) != "true" {
		return nil, fmt.Errorf("shell cards are off: the operator turns them on in footplate's settings, on the hosted web's Config page or on the yard's machine with yardr settings set %s true", ShellCardsSetting)
	}
	if dir, line, _ := strings.Cut(strings.Join(run.General, "\x00"), "\x00"); strings.TrimSpace(line) == "" || strings.ContainsFunc(dir+line, unicode.IsControl) || NoteLetters(dir+line) != dir+line || len(line) > MaxRunDepotTest || !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, fmt.Errorf("a shell card carries two words, a directory and one line, and shows both whole: the directory absolute and clean, the line not empty and at most %d bytes, neither with a control character (a longer script goes in a file the line runs)", MaxRunDepotTest)
	}
	if namesYardr(run.General[1]) {
		return nil, fmt.Errorf("a shell card never runs yardr: file the command as its own card (R:), or as a general card (G:). If the line only names a path that ends in yardr, run it from that directory (D:)")
	}
	return shellCardFor(run.General, now().Add(generalTTL)), nil
}

// namesYardr says whether a shell line has yardr as a word of its own or as the last part of a path. It
// stops an honest mistake, a refused command filed again as a shell line, and is no guard: a shell can
// spell the name in ways no reading of the text finds, so the card still says the line can run yardr.
func namesYardr(line string) bool {
	return slices.ContainsFunc(strings.FieldsFunc(line, func(r rune) bool {
		return unicode.IsSpace(r) || strings.ContainsRune("'\"\\=;&|(){}<>$`", r)
	}), func(word string) bool { return word[strings.LastIndex(word, "/")+1:] == "yardr" })
}

// shellCardFor is the general card with the shell's words: no numbered word, whose cut would hide a long line.
func shellCardFor(words []string, expiry time.Time) *AskRun {
	card := generalCardFor(words, expiry, false)
	card.Shell, card.Description = true, "a shell line, not a yardr command, shown whole and unchecked"
	card.Does = []string{"The yard has not checked this command: approving runs it as typed, as the user the yard runs as.",
		"It cannot show what a program or script it starts will do. It can read every file that user reads, the yard's own among them, and it can run yardr as that user.",
		"Your agent's own permission checks do not apply to it: your yes stands in their place.",
		"No way back is shown: nothing here says how to undo it.",
		"It stops after 2 minutes. What it prints is told to the agents that read the bead.",
		fmt.Sprintf("It is good until %s.", expiry.Local().Format("15:04:05"))}
	return &card
}

func (r AskRun) approveLine(to string) string {
	if r.Shell {
		return "  when you approve, the yard runs this on its machine as the user the yard runs as, and nothing else:"
	}
	return fmt.Sprintf("  when you approve, the yard runs this as %s, and nothing else:", to)
}

// takenBackLines are the card's take-back line: none on a shell card, which has no way back.
func (r AskRun) takenBackLines() []string {
	if r.Shell {
		return nil
	}
	return []string{"  " + strings.ReplaceAll(NoteLetters(r.TakenBack()), "\n", "\n  ")}
}
