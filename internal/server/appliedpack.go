package server

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/version"
)

// A setup card of a pack yardr does not embed is carded from the directory
// the operator applied the pack from, and from nothing else: a pack the yard
// has no record of, one applied from a URL and one whose directory is no
// longer what was applied are applied again first, on an apply card. What
// the record keeps of the apply is the pin: the git commit the directory was
// at and that it was clean. A directory at that commit and still clean holds
// the bytes the operator applied, whoever has written to the repository
// since, so the card is of what the operator already did, and it shows
// every byte of it for their approval as a card of an embedded pack does.

// appliedReaderFor is the reading of a pack the operator applied from a
// directory that the server registers on its store
// (store.SetAppliedPackReader): a setup card is carded from it where
// packReaderFor says yardr embeds no pack of that name, and a pack apply
// card never is. home is the yard's, as packReaderFor's.
func appliedReaderFor(home string) store.PackReader {
	return func(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API) (*store.PackReading, error) {
		reading, _, err := readApplied(ctx, name, depot, mappings, yard, home)
		return reading, err
	}
}

// readApplied is the reading of the pack of a name the operator applied from
// a directory, with the pack it was read from: the carrying out of an
// approved setup applies that same load, so what the card was held to, the
// plan and the files it copies are one reading of each file (Pack keeps its
// first read). A pack that is not of kind source is read for its kind
// alone: a setup card refuses it in the words it has for any such pack, and
// nothing of it is carded, so nothing of it needs pinning.
func readApplied(ctx context.Context, name string, depot string, mappings store.Mappings, yard store.API, home string) (*store.PackReading, *pack.Pack, error) {
	p, label, err := appliedPack(ctx, name, yard)
	if err != nil {
		return nil, nil, err
	}
	if p.Kind != pack.KindSource {
		return &store.PackReading{Name: p.Name, Kind: p.Kind, Label: label, Build: version.Describe()}, p, nil
	}
	reading, err := readPack(ctx, p, p.ReadFile, label, name, depot, mappings, yard, home)
	return reading, p, err
}

// appliedPack loads the pack of a name from the directory the yard's record
// of its apply names, held to what the record kept: the directory is still
// at the commit the apply found it at, and clean, as it was. The label says
// where it was read from, as the embedded reading's says whose binary it
// was: the directory and the commit.
func appliedPack(ctx context.Context, name string, yard store.API) (*pack.Pack, string, error) {
	recs, err := yard.Packs(ctx)
	if err != nil {
		return nil, "", err
	}
	// A pack of kind source is applied into the yard and no depot, whose
	// record stands first; any other record is of a pack for a depot, which
	// no setup card is of.
	var rec *store.PackImport
	for i := range recs {
		if recs[i].Pack == name && (rec == nil || recs[i].Depot == "") {
			rec = &recs[i]
		}
	}
	const not = "yardr embeds no connector of that name"
	if rec == nil {
		return nil, "", fmt.Errorf("connector %s: %s, and this yard has no record of applying one from a directory: apply it first %s, and ask the setup card after", name, not, applyCard("connector", "<folder>"))
	}
	noun, cmd := pack.RecordNoun(*rec), "line"
	if noun == "connector" {
		cmd = "connector"
	}
	switch {
	case pack.IsURL(rec.Source):
		return nil, "", fmt.Errorf("%s %s: %s, and this yard applied it from the URL %s: no setup card is asked of one at a URL. A card applies it (--run %s apply <url> --sha256 <digest>), its account goes on its source's secret card, and its calls on source grant cards", noun, name, not, rec.Source, cmd)
	case !filepath.IsAbs(rec.Source):
		return nil, "", fmt.Errorf("%s %s: %s, and this yard's record of it names %q, which is no directory it was applied from: apply it %s, and ask the setup card after", noun, name, not, rec.Source, applyCard(cmd, "<folder>"))
	}
	dir, again := rec.Source, applyCard(cmd, rec.Source)
	p, err := pack.LoadDir(dir)
	if err != nil {
		return nil, "", fmt.Errorf("%s %s: the directory %s it was applied from does not hold it now: %w: apply it again %s, and ask the setup card after", pack.RecordNoun(*rec), name, dir, err, again)
	}
	if p.Name != name {
		return nil, "", fmt.Errorf("%s %s: the directory %s it was applied from holds %s %s now: apply it again %s, and ask the setup card after", pack.RecordNoun(*rec), name, dir, p.Noun(), p.Name, again)
	}
	label := dir
	if rec.Commit != "" {
		label += " at " + commit12(rec.Commit)
	}
	// What is carded of a pack that is not of kind source is its kind alone.
	if p.Kind != pack.KindSource {
		return p, label, nil
	}
	// The record is the card's trust, and anyone of the crew may write
	// one over the socket: only an apply the operator made, or approved
	// on a card, which records them too, is trusted. A yard with no
	// operator holds nothing to anyone, as the operator's checks do.
	users, err := yard.Users(ctx)
	if err != nil {
		return nil, "", err
	}
	ops := store.Operators(users)
	if len(ops) == 0 {
		var settings map[string]string
		if settings, err = yard.Settings(ctx); err != nil {
			return nil, "", err
		}
		if by := settings[store.OperatorSetting]; by != "" {
			ops = []string{by}
		}
	}
	if len(ops) > 0 && !slices.Contains(ops, rec.By) {
		by := rec.By
		if by == "" {
			by = "nobody"
		}
		return nil, "", fmt.Errorf("connector %s: this yard's record of it says %s applied it from %s, and a setup card is of a connector %s applied, or approved the apply card of: apply it again %s, and ask the setup card after", name, by, dir, store.OperatorWords(ops), again)
	}
	switch {
	case rec.Commit == "":
		return nil, "", fmt.Errorf("connector %s: it was applied from %s, which was in no git repository then, so there is no commit to pin a setup card to: keep the connector in a repository and apply it again %s", name, dir, again)
	case rec.Dirty:
		return nil, "", fmt.Errorf("connector %s: it was applied from %s with uncommitted changes, so no commit says what was applied: commit them and apply it again %s", name, dir, again)
	}
	sha, dirty := pack.Commit(dir)
	switch {
	case sha == "":
		return nil, "", fmt.Errorf("connector %s: %s is in no git repository now, or git cannot say, so nothing pins it to the commit %s it was applied at: apply it again %s", name, dir, commit12(rec.Commit), again)
	case sha != rec.Commit:
		return nil, "", fmt.Errorf("connector %s: %s is at the commit %s now, not the %s it was applied at: apply it again %s, and ask the setup card after", name, dir, commit12(sha), commit12(rec.Commit), again)
	case dirty:
		return nil, "", fmt.Errorf("connector %s: %s has uncommitted changes now, and a setup card is held to the commit %s it was applied at: commit or drop them, or apply it again %s", name, dir, commit12(rec.Commit), again)
	}
	return p, label, nil
}

// applyCard is how the folder dir is applied so that a setup card can be of
// it: on an apply card, whose record names the operator who approved it as
// their own apply does. The card reads a folder inside a depot's main
// checkout alone; one elsewhere is the operator's to apply by hand.
func applyCard(cmd, dir string) string {
	return fmt.Sprintf("on a card, from a folder inside a depot's main checkout (--run %s apply %s)", cmd, dir)
}

// commit12 is a commit as the card's label and yardr pack list name it: its
// first twelve characters.
func commit12(sha string) string { return sha[:min(12, len(sha))] }
