package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// A started delegated pack record carries its import's writes for
// delegatedPackTTL alone: past it, a write under the record is refused
// as any write of the yardmaster's is, and the record still finishes.
func TestDelegatedPackRecordExpires(t *testing.T) {
	// Sequential: delegatedPackTTL, which every delegated pack write reads.
	s, err := openStore(t, filepath.Join(t.TempDir(), "yard.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close(context.Background()) })
	ctx := context.Background()
	if err := s.SetSetting(ctx, OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	for _, r := range []string{"yardmaster", "clerk"} {
		if _, err := s.PutCrew(ctx, CrewMember{Name: r, Runner: "herdr"}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.PutGroup(ctx, Group{Name: "builders", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude", "model": "sonnet"}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(ctx, DelegationSetting, "true", "jo"); err != nil {
		t.Fatal(err)
	}
	s.SetPackReader(func(_ context.Context, name string, depot string, _ Mappings, _ API) (*PackReading, error) {
		return &PackReading{Name: "starter", Kind: "git", Depot: depot, Digest: "abc123", Plan: &AskPlan{Objects: []AskPlanObject{
			{Kind: "group", Name: "builders", Action: "change"},
		}}}, nil
	})
	if err := s.Mail(ctx, "yardmaster", "apply the pack for me", "jo"); err != nil {
		t.Fatal(err)
	}
	mail, err := s.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dctx := WithDelegation(ctx, DelegatedCall{For: "jo", Mail: mail, Command: "yardr pack apply starter --depot shed"})
	id, err := s.StartDelegatedPack(dctx, DelegatedPackStart{Pack: "starter", Depot: "shed", Digest: "abc123",
		Objects: []DelegatedPackObject{{Kind: "group", Name: "builders", Action: "change"}}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	packCtx := WithDelegatedPack(dctx, id)
	if err := s.PutGroup(packCtx, Group{Name: "builders", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude", "model": "sonnet"}}, "yardmaster"); err != nil {
		t.Fatalf("a write under a fresh record: %v", err)
	}

	old := delegatedPackTTL
	delegatedPackTTL = -time.Hour
	t.Cleanup(func() { delegatedPackTTL = old })
	if err := s.PutGroup(packCtx, Group{Name: "builders", Runner: "herdr", Limit: 1, Config: map[string]any{"kind": "claude", "model": "sonnet"}}, "yardmaster"); err == nil {
		t.Error("a write under an expired started record was let through")
	}
	// A record an earlier build started carries its small body in the record,
	// not in a blob: the finish moves it to the blob, where every pack
	// record's body stands.
	if err := s.write(func(w *wtx) error {
		rec := new(Delegation)
		if _, err := get(w.Tx, bDelegations, seqKey(id), rec); err != nil {
			return err
		}
		body, err := w.delegationBody(rec)
		if err != nil {
			return err
		}
		rec.DelegatedBody, rec.Blob = body, nil
		return put(w.Tx, bDelegations, seqKey(id), rec)
	}); err != nil {
		t.Fatal(err)
	}
	if rec, err := s.Delegation(ctx, id, "jo"); err != nil || rec.Blob != nil || rec.Pack != "starter" {
		t.Fatalf("started record = %+v, %v; want its body in the record", rec, err)
	}
	if err := s.FinishDelegatedPack(dctx, id, false, nil, "the run timed out", "yardmaster"); err != nil {
		t.Errorf("an expired record no longer finishes: %v", err)
	}
	rec, err := s.Delegation(ctx, id, "jo")
	if err != nil || rec.State != "failed" || rec.Blob == nil || !reflect.DeepEqual(rec.DelegatedBody, DelegatedBody{}) {
		t.Fatalf("record = %+v, %v; want failed, its body in the blob and none in the record", rec, err)
	}
	if body, err := s.DelegationBlob(ctx, id, "jo"); err != nil || body.Pack != "starter" || body.Command == "" || body.Error != "the run timed out" {
		t.Errorf("body = %+v, %v; want the pack, the command and the error", body, err)
	}
}

// A record of a run from the packs repository, which no run leaves any more,
// still reads whole: the URL, the digest and the digest that stood before.
func TestOldRepositoryRecordReadsWhole(t *testing.T) {
	t.Parallel()
	y := newAskYard(t)
	if err := y.SetSetting(y.ctx, OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	old := &Delegation{ID: 1, State: "done", For: "jo", Of: "pack starter in depot shed", DelegatedBody: DelegatedBody{
		Pack: "starter", From: "https://repo.example.com/starter/", Digest: "def456", Prior: "abc123",
	}}
	if err := y.write(func(w *wtx) error { return put(w.Tx, bDelegations, seqKey(old.ID), old) }); err != nil {
		t.Fatal(err)
	}
	got, err := y.Delegation(y.ctx, 1, "jo")
	if err != nil || got.From != old.From || got.Digest != old.Digest || got.Prior != old.Prior {
		t.Fatalf("the old record = %+v, %v; want its URL and both digests", got, err)
	}
}

// A base that moves between the check of a delegated run and its write refuses
// the run: what was checked is the twin of a base that stands no more.
func TestDelegatedBaseMovedAfterItsCheck(t *testing.T) {
	t.Parallel()
	y := newAskYard(t)
	dir := y.gitDepotWith(t, "web", map[string]string{".yardr/test": "make test\n"})
	gitRun(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")
	if _, err := y.PutCrew(y.ctx, CrewMember{Name: "yardmaster", Runner: "herdr"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	for key, value := range map[string]string{OperatorSetting: "mckean", DelegationSetting: "mail"} {
		if err := y.SetSetting(y.ctx, key, value, "mckean"); err != nil {
			t.Fatal(err)
		}
	}
	if err := y.Mail(y.ctx, "yardmaster", "base web on origin", "mckean"); err != nil {
		t.Fatal(err)
	}
	mail, err := y.Head(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithDelegation(y.ctx, DelegatedCall{For: "mckean", Mail: mail})
	run := Depot{Name: "web", Path: dir, Base: "origin/main"}
	checked, err := y.delegatedBase(ctx, run, "yardmaster")
	if err != nil || checked == nil {
		t.Fatalf("the check = %v, %v; want the depot it read", checked, err)
	}
	if err := y.PutDepot(y.ctx, Depot{Name: "web", Path: dir, Base: "origin/main"}, "mckean"); err != nil {
		t.Fatal(err)
	}
	if err := y.putCheckedDepot(ctx, run, "yardmaster", checked); err == nil || !strings.Contains(err.Error(), "its base or path changed while this run was checked, and its base is origin/main now") {
		t.Errorf("the write after the base moved: %v", err)
	}
	if d, err := y.GetDepot(y.ctx, "web"); err != nil || d.Base != "origin/main" {
		t.Errorf("web = %+v, %v; want the operator's base", d, err)
	}
	if recs, err := y.Delegations(y.ctx, "mckean", 0); err != nil || len(recs) != 0 {
		t.Errorf("the refused run left %v, %v", recs, err)
	}
}

// An import record under a started delegated pack record is held in every
// field but its objects, its time and its actor, the ones no socket caller
// can set among them (ApprovedBead and ApprovedAsk are json:"-"): a field
// added to PackImport later is held until the reading says it, and this
// test says which sample to forge it with.
func TestPackImportHeldHoldsEveryField(t *testing.T) {
	t.Parallel()
	rec := &Delegation{ID: 7, Import: &PackImport{Pack: "starter", Depot: "shed", Source: "embedded in yardr test"}}
	imp := PackImport{Pack: "starter", Depot: "shed", Source: "embedded in yardr test", Objects: []PackObject{{Kind: "group", Name: "builders"}}, At: time.Now(), By: "yardmaster"}
	if err := packImportHeld(rec, imp); err != nil {
		t.Fatalf("the held record itself: %v", err)
	}
	samples := map[reflect.Type]string{
		reflect.TypeOf(""):                           `"x"`,
		reflect.TypeOf(false):                        `true`,
		reflect.TypeOf(uint64(0)):                    `1`,
		reflect.TypeOf([]string{}):                   `["a"]`,
		reflect.TypeOf(map[string]string{}):          `{"a":"b"}`,
		reflect.TypeOf(map[string]int{}):             `{"a":1}`,
		reflect.TypeOf(map[string]map[string]bool{}): `{"a":{"b":true}}`,
	}
	typ := reflect.TypeOf(imp)
	for i := range typ.NumField() {
		field := typ.Field(i)
		if field.Name == "Objects" || field.Name == "At" || field.Name == "By" {
			continue
		}
		sample, ok := samples[field.Type]
		if !ok {
			t.Fatalf("PackImport.%s is a %s: add a sample of it to this test", field.Name, field.Type)
		}
		forged := imp
		if err := json.Unmarshal([]byte(sample), reflect.ValueOf(&forged).Elem().Field(i).Addr().Interface()); err != nil {
			t.Fatal(err)
		}
		if err := packImportHeld(rec, forged); err == nil || !strings.Contains(err.Error(), "record 7") {
			t.Errorf("a record with %s forged: %v", field.Name, err)
		}
	}
}

// An object of an import record under a started delegated pack record is
// held in every field, now that the reading carries the objects: a field
// added to PackObject later is held until the reading says it, and this
// test says which sample to forge it with. The reading's object that stands
// under the same identity is the one the record is held to, an empty table
// is none, and no object of the reading is no object to hold it to.
func TestPackObjectHeldHoldsEveryField(t *testing.T) {
	t.Parallel()
	group := PackObject{Kind: "group", Name: "builders", Binds: "reviewers"}
	src := PackObject{Kind: "source", Name: "linear", SHA256: "abc"}
	rec := &Delegation{ID: 7, Import: &PackImport{Objects: []PackObject{group, src}}}
	if err := packObjectHeld(rec, "starter", group); err != nil {
		t.Fatalf("the held object itself: %v", err)
	}
	samples := map[reflect.Type]string{
		reflect.TypeOf(""):                  `"x"`,
		reflect.TypeOf(false):               `true`,
		reflect.TypeOf([]string{}):          `["x"]`,
		reflect.TypeOf(&Subscription{}):     `{"source":"x","scope":"y"}`,
		reflect.TypeOf(map[string]string{}): `{"a":"b"}`,
		reflect.TypeOf([]Say{}):             `[{"where":{"a":"b"},"outcome":"x"}]`,
		reflect.TypeOf([]Make{}):            `[{"where":{"a":"b"},"type":"x","stage":"y"}]`,
	}
	typ := reflect.TypeOf(group)
	for i := range typ.NumField() {
		field := typ.Field(i)
		sample, ok := samples[field.Type]
		if !ok {
			t.Fatalf("PackObject.%s is a %s: add a sample of it to this test", field.Name, field.Type)
		}
		forged := group
		if field.Name == "SHA256" {
			forged = src
		}
		if err := json.Unmarshal([]byte(sample), reflect.ValueOf(&forged).Elem().Field(i).Addr().Interface()); err != nil {
			t.Fatal(err)
		}
		if err := packObjectHeld(rec, "starter", forged); err == nil || !strings.Contains(err.Error(), "record 7") {
			t.Errorf("an object with %s forged: %v", field.Name, err)
		}
	}
	if err := packObjectHeld(&Delegation{ID: 7}, "starter", group); err == nil || !strings.Contains(err.Error(), "stands on no delegated record 7") {
		t.Errorf("an object against a record that holds none: %v", err)
	}

	// An empty table, an empty filter and none are the same object, as the
	// store keeps them and as a caller over the socket sends them; the
	// comparison changes neither the held object nor the caller's.
	hook := PackObject{Kind: "map", Name: "github", CrewMember: "yardmaster", Says: []Say{{Outcome: "done"}}, Makes: []Make{{Type: "task", Stage: "new"}}}
	sub := PackObject{Kind: "subscription", CrewMember: "yardmaster", Subscription: &Subscription{Source: "yardr", Scope: "all"}}
	rec.Import.Objects = append(rec.Import.Objects, hook, sub)
	emptied := hook
	emptied.Map, emptied.Says, emptied.Makes = map[string]string{}, []Say{{Outcome: "done", Where: map[string]string{}}}, []Make{{Type: "task", Stage: "new", Where: map[string]string{}}}
	subbed := sub
	subbed.Subscription = &Subscription{Source: "yardr", Scope: "all", Where: map[string]string{}}
	for name, po := range map[string]PackObject{"a map with empty tables": emptied, "a subscription with an empty filter": subbed} {
		if err := packObjectHeld(rec, "starter", po); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if emptied.Says[0].Where == nil || subbed.Subscription.Where == nil || rec.Import.Objects[2].Says[0].Where != nil || rec.Import.Objects[3].Subscription.Where != nil {
		t.Error("the comparison changed an object it was given")
	}

	// Objects the reading names under one identity (Key) are each the
	// record's to be: two scopes of one subscription are two subscriptions.
	other := PackObject{Kind: "subscription", CrewMember: "yardmaster", Subscription: &Subscription{Source: "yardr", Scope: "mine"}}
	rec.Import.Objects = append(rec.Import.Objects, other)
	for name, po := range map[string]PackObject{"the first scope": sub, "the second scope": other} {
		if err := packObjectHeld(rec, "starter", po); err != nil {
			t.Errorf("%s of a subscription the reading names twice: %v", name, err)
		}
	}
	third := PackObject{Kind: "subscription", CrewMember: "yardmaster", Subscription: &Subscription{Source: "yardr", Scope: "forged"}}
	if err := packObjectHeld(rec, "starter", third); err == nil || strings.Contains(err.Error(), "forged") || !strings.Contains(err.Error(), "with its subscription as") {
		t.Errorf("a third scope of a subscription the reading names twice: %v", err)
	}
}
