package store_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// A delegated start of a line read from a URL is refused before anything of it
// is read, whatever it is pinned to and from whatever host: the fetcher the
// line's card reads through is never called, and no record is left.
func TestDelegatedPackByURLIsRefusedBeforeAnyFetch(t *testing.T) {
	t.Parallel()
	y := newDelegationYard(t)
	read := 0
	y.own.SetPackFetcher(func(context.Context, string, string) (store.PackReader, error) {
		read++
		return fakePackReader, nil
	})
	y.own.SetPackReader(func(ctx context.Context, name, depot string, m store.Mappings, yard store.API) (*store.PackReading, error) {
		read++
		return fakePackReader(ctx, name, depot, m, yard)
	})
	for _, url := range []string{"https://raw.githubusercontent.com/yardr-dev/yardr-packs/main/starter/", "http://example.com/starter/"} {
		_, err := y.api.StartDelegatedPack(y.as(y.mail, "yardr line apply "+url+" --sha256 abc123 --depot shed"), store.DelegatedPackStart{
			Pack: "starter", Depot: "shed", Digest: "abc123", Source: url,
			Objects: []store.DelegatedPackObject{{Kind: "group", Name: "builders", Action: "change"}, {Kind: "file", Name: "roles/builder.md", Action: "create"}},
		}, "yardmaster")
		if err == nil || !strings.Contains(err.Error(), "goes on a card (R: line apply <url> --sha256 <digest>") {
			t.Errorf("a start from %s: %v", url, err)
		}
	}
	if read != 0 {
		t.Errorf("the refused starts read the line %d times", read)
	}
	if _, err := y.api.Delegation(y.ctx, 1, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused start left a record: %v", err)
	}
}

// A line whose reading would start a kind the yard does not run, as --bind can
// name one, is refused at its start with no record; one on a kind the yard runs
// starts. A target that leaves the kind of a new group open opens none: the
// write is held to the same.
func delegatedPackKindCases(t *testing.T) {
	t.Helper()
	y := newDelegationYard(t)
	ctx := y.as(y.mail, "yardr line apply starter --depot shed --bind reviewers=pi")
	start := func(kind, name, target string) (uint64, error) {
		y.own.SetPackReader(func(_ context.Context, _, depot string, _ store.Mappings, _ store.API) (*store.PackReading, error) {
			return &store.PackReading{Name: "starter", Kind: "git", Depot: depot, Digest: "abc123",
				Plan:    &store.AskPlan{Objects: []store.AskPlanObject{{Kind: kind, Name: name, Action: "create"}}},
				Targets: map[string]string{kind + "\x00" + name: target}}, nil
		})
		return y.api.StartDelegatedPack(ctx, store.DelegatedPackStart{Pack: "starter", Depot: "shed", Digest: "abc123",
			Objects: []store.DelegatedPackObject{{Kind: kind, Name: name, Action: "create"}}}, "yardmaster")
	}
	for _, c := range [][3]string{
		{"group", "reviewers", `{"name":"reviewers","runner":"herdr","limit":1,"config":{"kind":"pi"}}`},
		{"group", "builders", `{"name":"builders","runner":"herdr","limit":1,"config":{"kind":"pi"}}`},
		{"crew", "scribe", `{"runner":"herdr","config":{"kind":"pi"}}`},
	} {
		if _, err := start(c[0], c[1], c[2]); err == nil || !strings.Contains(err.Error(), "runs pi on the machine's own login") || !strings.HasSuffix(err.Error(), "nothing was written") {
			t.Errorf("a line that starts %s %s on pi: %v", c[0], c[1], err)
		}
	}
	if _, err := y.api.Delegation(y.ctx, 1, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a refused start left a record: %v", err)
	}
	for _, c := range []struct {
		target, kind string
		refused      bool
	}{
		{`{"name":"reviewers","runner":"herdr","limit":1,"config":{}}`, "pi", true},
		{`{"name":"reviewers","runner":"herdr","limit":1,"config":{"kind":"codex"}}`, "codex", false},
	} {
		id, err := start("group", "reviewers", c.target)
		if err != nil {
			t.Fatal(err)
		}
		err = y.api.PutGroup(store.WithDelegatedPack(ctx, id), store.Group{Name: "reviewers", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": c.kind}}, "yardmaster")
		if (err != nil) != c.refused || (err != nil && !strings.Contains(err.Error(), "runs pi")) {
			t.Errorf("the group written on %s under the target %s: %v", c.kind, c.target, err)
		}
	}
}
