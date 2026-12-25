package pack_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// delegatedPackYard is a yard with delegation on (newDelegationYard's
// recipe), depot web, and the delegated context a yardmaster's pack
// apply runs under, citing jo's mail. It also answers the setter for
// the plan the store's reading of the pack is held to: a test sets the
// plan it built, as the server's reading derives the plan of the pack
// yardr embeds, before it applies it.
func delegatedPackYard(t *testing.T) (store.API, pack.Options, context.Context, func(*pack.Plan)) {
	t.Helper()
	st, own := storetest.NewOwned(t)
	var current *pack.Plan
	reading := func(_ context.Context, name string, depot string, _ store.Mappings, _ store.API) (*store.PackReading, error) {
		if current == nil || current.Pack != name {
			return nil, errors.New("pack " + name + ": yardr embeds no pack of that name")
		}
		r := &store.PackReading{Name: name, Kind: current.Kind, Depot: depot, Digest: current.Digest, Plan: &store.AskPlan{}, Targets: map[string]string{},
			Label: "embedded in yardr test", Build: "test"}
		// The record the plan leaves of its import, as the server's reading
		// derives it from the same plan: the apply's own is held to it.
		imp := current.ImportRecord(pack.ApplyOptions{})
		r.Import = &imp
		for _, o := range current.Objects {
			ao := store.AskPlanObject{Kind: o.Kind, Name: o.Name, Action: o.Action}
			for _, c := range o.Changes {
				ao.Changes = append(ao.Changes, store.AskChange{Field: c.Field, Old: oString(c.Old), New: oString(c.New)})
			}
			r.Plan.Objects = append(r.Plan.Objects, ao)
			if o.Kind == "source" && o.Source != nil {
				r.Sources = append(r.Sources, store.AskSource{Name: o.Source.Name, Text: o.Source.Text})
			}
			if o.Kind == "subscription" && (o.Action == pack.Create || o.Action == pack.Change) {
				target, err := json.Marshal(o.Subscription)
				if err != nil {
					return nil, err
				}
				r.Targets[o.Kind+"\x00"+o.Name] = string(target)
			}
		}
		return r, nil
	}
	own.SetPackReader(reading)
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AddUser(ctx, "ada", "jo"); err != nil {
		t.Fatal(err)
	}
	// The clerk runs codex, which the answers give the starter line's reviewers:
	// a delegated apply starts no kind the yard does not run already.
	for r, kind := range map[string]string{"yardmaster": "claude", "clerk": "codex"} {
		if _, err := st.PutCrew(ctx, store.CrewMember{Name: r, Runner: "herdr", Config: map[string]any{"kind": kind}}, "jo"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PutDepot(ctx, store.Depot{Name: "web", Base: "main"}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.DelegationSetting, "true", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.Mail(ctx, "yardmaster", "apply the pack for me", "jo"); err != nil {
		t.Fatal(err)
	}
	mail, err := st.Head(ctx)
	if err != nil {
		t.Fatal(err)
	}
	dctx := store.WithDelegation(ctx, store.DelegatedCall{For: "jo", Mail: mail, Command: "yardr pack apply starter --depot web"})
	return st, pack.Options{Depot: "web", Home: t.TempDir()}, dctx, func(p *pack.Plan) { current = p }
}

// oString is a plan change's value as a card prints it.
func oString(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprintf("%v", v)
}

// embeddedPack is the pack in dir as the command loads one yardr embeds.
func embeddedPack(t *testing.T, dir string) *pack.Pack {
	t.Helper()
	p := load(t, dir)
	p.Dir = "embedded in yardr test"
	return p
}

// withLinearAs declares the pack's linear source in the yard as jo:
// withLinear's actor is the operator of its own yards, and this one's
// operator is jo.
func withLinearAs(t *testing.T, st store.API) {
	t.Helper()
	if _, err := st.PutSource(ctx, "linear.yaml", linearDecl, "jo"); err != nil {
		t.Fatal(err)
	}
}

// latestDelegated is the newest delegated record as jo reads it.
func latestDelegated(t *testing.T, st store.API) *store.Delegation {
	t.Helper()
	for id := uint64(64); id > 0; id-- {
		if d, err := st.Delegation(ctx, id, "jo"); err == nil {
			return d
		}
	}
	t.Fatal("no delegated record")
	return nil
}

// packTelling is the newest mail the yard sent jo.
func packTelling(t *testing.T, st store.API) string {
	t.Helper()
	evs, err := st.Events(ctx, "", 50)
	if err != nil {
		t.Fatal(err)
	}
	text := ""
	for _, e := range evs {
		if e.Kind == "mail" && e.Actor == "yard" && store.MailReceiver(e) == "jo" {
			text, _ = e.Data["text"].(string)
		}
	}
	return text
}

// delegatedBody is a record's body, from its blob where it stands there.
func delegatedBody(t *testing.T, st store.API, rec *store.Delegation) store.DelegatedBody {
	t.Helper()
	if rec.Blob == nil {
		return rec.DelegatedBody
	}
	body, err := st.DelegationBlob(ctx, rec.ID, "jo")
	if err != nil {
		t.Fatal(err)
	}
	return *body
}

// A delegated apply past 4 KiB of before-state holds the complete prior
// state in its record's blob: setting a changed hook back from the blob
// restores what stood, while differing files and groups are left untouched.
func TestDelegatedApplyPastInlineBeforeStateRestores(t *testing.T) {
	st, o, dctx, setPlan := delegatedPackYard(t)
	withLinearAs(t, st)
	ghText, err := os.ReadFile(filepath.Join("..", "..", "packs", "github", "github.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutSource(ctx, "github.yaml", string(ghText), "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetIdentity(ctx, "yardmaster", "github", store.Identity{ID: "ym-bot"}, "jo"); err != nil {
		t.Fatal(err)
	}
	dir := copyStarter(t)
	applyAs(t, st, build(t, st, load(t, dir), o), answers, "jo")
	// Give the github hook a large standing says table so its before-state
	// exceeds the 4 KiB inline threshold and goes into a blob on the delegated
	// apply when the pack adds a new line.
	bigNote := strings.Repeat("standing-note ", 350)
	standing := store.Hook{Name: "gh", Source: "github", SecretFile: "/yard/gh.secret", As: "yardmaster",
		Says: []store.Say{{Where: map[string]string{"event": "pull_request", "action": "labeled", "label": "standing"}, Outcome: "question", Note: bigNote}}}
	if _, err := st.PutHook(ctx, standing, "jo"); err != nil {
		t.Fatal(err)
	}
	// Changing a group limit and role in the pack reports differs and leaves
	// both untouched; adding the starter's missing says lines writes the hook.
	manifest := filepath.Join(dir, "line.yaml")
	text, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte(strings.Replace(string(text), "limit: 5", "limit: 2", 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	role := filepath.Join(dir, "roles", "builder.md")
	if err := os.WriteFile(role, []byte("the second builder role\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := load(t, dir)
	p.Dir = "embedded in yardr test"
	plan := build(t, st, p, o)
	setPlan(plan)
	installed := find(t, plan, "file", "roles/builder.md").File.To
	stood, err := os.ReadFile(installed)
	if err != nil {
		t.Fatal(err)
	}
	res, err := pack.Apply(dctx, st, plan, pack.ApplyOptions{Answers: answered(t, plan, answers), Actor: "yardmaster"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Recorded || res.Created == 0 {
		t.Fatalf("delegated import = %+v", res)
	}
	rec := latestDelegated(t, st)
	if rec.State != "done" || rec.Blob == nil {
		t.Fatalf("record = state %q blob %v, want done with the before-state in a blob", rec.State, rec.Blob)
	}
	body := delegatedBody(t, st, rec)
	if body.Pack != "starter" || body.Digest != plan.Digest {
		t.Errorf("record holds pack %q digest %q, want starter %q", body.Pack, body.Digest, plan.Digest)
	}
	var fileObj, groupObj, mapObj *store.DelegatedPackObject
	for i := range body.Objects {
		switch body.Objects[i].Kind + " " + body.Objects[i].Name {
		case "file roles/builder.md":
			fileObj = &body.Objects[i]
		case "group web-builders":
			groupObj = &body.Objects[i]
		case "map hook gh as yardmaster":
			mapObj = &body.Objects[i]
		}
	}
	if fileObj == nil || fileObj.Action != pack.Differs {
		t.Fatalf("file object in the record = %+v, want differs", fileObj)
	}
	if groupObj == nil || groupObj.Action != pack.Differs {
		t.Fatalf("group object in the record = %+v, want differs", groupObj)
	}
	if mapObj == nil || !mapObj.Had || !strings.Contains(mapObj.Before, "standing-note") || len(mapObj.Before) < 4096 {
		t.Fatalf("map object in the record = %+v, want the full hook before-state in the blob", mapObj)
	}
	if _, err := st.Delegation(ctx, rec.ID, "ada"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("ada reads the record: %v", err)
	}
	for _, want := range []string{"state: started", "state: done"} {
		if !strings.Contains(packTelling(t, st), want) && want == "state: done" {
			t.Errorf("the telling lacks %q", want)
		}
	}

	// Differing role and group stayed untouched; restoring the hook from the
	// blob restores what stood.
	if data, err := os.ReadFile(installed); err != nil || string(data) != string(stood) {
		t.Fatalf("installed role after the apply = %d bytes, %v; want the standing text untouched", len(data), err)
	}
	if g, err := st.GetGroup(ctx, "web-builders"); err != nil || g.Limit != 5 {
		t.Fatalf("builders after apply = %+v, %v; want limit 5 untouched", g, err)
	}
	var h store.Hook
	if err := json.Unmarshal([]byte(mapObj.Before), &h); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutHook(ctx, h, "jo"); err != nil {
		t.Fatal(err)
	}
	if got, err := st.GetHook(ctx, "gh"); err != nil || !store.SameSays(got.Says, standing.Says) {
		t.Errorf("restored hook = %+v, %v; want standing says", got, err)
	}
}

// A write that fails on the second route object leaves a failed record naming
// what was written, the before-state and an outcome mail, with the
// partial import standing: applying again finishes it.
func TestDelegatedApplySecondObjectFailureLeavesFailedRecord(t *testing.T) {
	st, o, dctx, setPlan := delegatedPackYard(t)
	dir := copyStarter(t)
	withLinearAs(t, st)
	plan := build(t, st, embeddedPack(t, dir), o)
	setPlan(plan)
	var routes []string
	for _, obj := range plan.Objects {
		if obj.Kind == "route" && (obj.Action == pack.Create || obj.Action == pack.Change) {
			routes = append(routes, obj.Name)
		}
	}
	if len(routes) < 2 {
		t.Fatalf("plan has %d route writes, want at least 2", len(routes))
	}
	_, err := pack.Apply(dctx, &failing{API: st, left: 2}, plan, pack.ApplyOptions{Answers: answered(t, plan, answers), Actor: "yardmaster"})
	if err == nil || !strings.Contains(err.Error(), "the disk is full") {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "route "+routes[1]) {
		t.Errorf("failed object = %v, want second route %s", err, routes[1])
	}
	if strings.Contains(err.Error(), "nothing is recorded") {
		t.Errorf("delegated apply failure says it left no record: %v", err)
	}
	rec := latestDelegated(t, st)
	body := delegatedBody(t, st, rec)
	if rec.State != "failed" || !strings.Contains(body.Error, "the disk is full") || len(body.Written) == 0 {
		t.Fatalf("record = state %q body %+v, want failed naming what was written", rec.State, body)
	}
	if len(body.Objects) == 0 {
		t.Error("the failed record holds no before-state")
	}
	if !strings.Contains(strings.Join(body.Written, "\n"), "route "+routes[0]) || strings.Contains(strings.Join(body.Written, "\n"), "route "+routes[1]) {
		t.Errorf("written objects = %v, want first route %s but not failed route %s", body.Written, routes[0], routes[1])
	}
	if text := packTelling(t, st); !strings.Contains(text, "state: failed") {
		t.Errorf("the telling = %q, want the failed outcome", text)
	}
	if recs, err := st.Packs(ctx); err != nil || len(recs) != 0 {
		t.Errorf("import records = %v, %v; want the partial import unrecorded", recs, err)
	}

	plan2 := build(t, st, embeddedPack(t, dir), o)
	setPlan(plan2)
	res, err := pack.Apply(dctx, st, plan2, pack.ApplyOptions{Answers: answered(t, plan2, answers), Actor: "yardmaster"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Recorded {
		t.Fatalf("applying again = %+v", res)
	}
	if rec := latestDelegated(t, st); rec.State != "done" {
		t.Errorf("after applying again the newest record is %q, want done", rec.State)
	}
	if groups, err := st.Groups(ctx); err != nil || len(groups) != 6 {
		t.Errorf("groups = %v, %v; want the finished import's 6", groups, err)
	}
}

// A connector of kind source is applied by a delegated run.
func TestDelegatedApplyAddsASource(t *testing.T) {
	dir := writePack(t, sourcePackFiles())
	st, _, dctx, setPlan := delegatedPackYard(t)
	o := pack.Options{Home: t.TempDir()}
	plan := build(t, st, embeddedPack(t, dir), o)
	setPlan(plan)
	if _, err := pack.Apply(dctx, st, plan, pack.ApplyOptions{Actor: "yardmaster"}); err != nil {
		t.Fatal(err)
	}
	if rec := latestDelegated(t, st); rec.State != "done" {
		t.Errorf("record state = %q, want done", rec.State)
	}
	if _, err := st.GetSource(ctx, "acme"); err != nil {
		t.Errorf("the source was not added: %v", err)
	}
	if recs, err := st.Packs(ctx); err != nil || len(recs) != 1 {
		t.Errorf("import records = %v, %v; want the import recorded", recs, err)
	}
}

// A plan that asks refuses a delegated apply whole: no record, and
// nothing written. A record that would pass the blob cap refuses the
// same way.
func TestDelegatedApplyAskingPlanAndOverCapRefuse(t *testing.T) {
	st, o, dctx, setPlan := delegatedPackYard(t)
	dir := copyStarter(t)
	withLinearAs(t, st)
	plan := build(t, st, embeddedPack(t, dir), o)
	setPlan(plan)
	if _, err := pack.Apply(dctx, st, plan, pack.ApplyOptions{Actor: "yardmaster"}); err == nil || !strings.Contains(err.Error(), "has no answer") {
		t.Fatalf("an asking plan's err = %v", err)
	}
	if _, err := st.Delegation(ctx, 1, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an asking plan left a record: %v", err)
	}
	if groups, err := st.Groups(ctx); err != nil || len(groups) != 0 {
		t.Errorf("groups = %v, %v; want nothing written", groups, err)
	}

	// A command and a server of two builds, as in the seconds between
	// an install and the server's restart: the pack the command loaded
	// names its own build and the server's reading another. The start
	// refuses naming both, where the import used to run whole and fail
	// at its own record.
	command := embeddedPack(t, dir)
	command.Dir = "embedded in yardr other"
	skewed := build(t, st, command, o)
	setPlan(skewed)
	if _, err := pack.Apply(dctx, st, skewed, pack.ApplyOptions{Answers: answered(t, skewed, answers), Actor: "yardmaster"}); err == nil ||
		!strings.Contains(err.Error(), "two builds") || !strings.Contains(err.Error(), `"embedded in yardr other"`) || !strings.Contains(err.Error(), `"embedded in yardr test"`) {
		t.Fatalf("an apply of a command of another build than the server's: err = %v", err)
	}
	if _, err := st.Delegation(ctx, 1, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an apply of another build left a record: %v", err)
	}
	if groups, err := st.Groups(ctx); err != nil || len(groups) != 0 {
		t.Errorf("groups = %v, %v; want nothing written", groups, err)
	}
	setPlan(plan)

	if err := st.SetSetting(ctx, store.BlobMaxSetting, "128", "jo"); err != nil {
		t.Fatal(err)
	}
	if _, err := pack.Apply(dctx, st, plan, pack.ApplyOptions{Answers: answered(t, plan, answers), Actor: "yardmaster"}); err == nil || !strings.Contains(err.Error(), "blob cap") {
		t.Fatalf("an over-cap apply's err = %v", err)
	}
	if _, err := st.Delegation(ctx, 1, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an over-cap apply left a record: %v", err)
	}
	if groups, err := st.Groups(ctx); err != nil || len(groups) != 0 {
		t.Errorf("groups = %v, %v; want nothing written", groups, err)
	}
}

// A delegated apply of a pack read from a URL is refused whole at its start:
// no record, and nothing written.
func TestDelegatedApplyOfAURLRefuses(t *testing.T) {
	dir := writePack(t, sourcePackFiles())
	origin, _ := serveRepository(t, "acme-pack", dir)
	st, o, dctx, setPlan := delegatedPackYard(t)
	o.Depot = ""
	p, err := pack.LoadRepository(origin, origin+"acme-pack/", build(t, st, load(t, dir), o).Digest)
	if err != nil {
		t.Fatal(err)
	}
	plan := build(t, st, p, o)
	setPlan(plan)
	if _, err := pack.Apply(dctx, st, plan, pack.ApplyOptions{Actor: "yardmaster"}); err == nil || !strings.Contains(err.Error(), "one by its URL goes on a card") {
		t.Errorf("a delegated apply of a URL: %v", err)
	}
	if _, err := st.GetSource(ctx, "acme"); err == nil {
		t.Error("the refused apply added the source")
	}
	if _, err := st.Delegation(ctx, 1, "jo"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the refused apply left a record: %v", err)
	}
}

// A delegated apply takes nothing. A take, a flow's as much as a file's, is
// refused whole before the record and the first object, one sentence for each
// name saying where the take is made, so that nothing is written, no record
// starts and no mail goes out, and the yard's flow and role stand as they
// were. The store's own refusal of a flow write its record does not name is
// not what stops it: that one came after the objects before it. The same
// takes by the operator, with no delegation, are carried out.
func TestDelegatedApplyRefusesATake(t *testing.T) {
	st, o, dctx, setPlan := delegatedPackYard(t)
	withLinearAs(t, st)
	dir := copyStarter(t)
	first := build(t, st, load(t, dir), o)
	applyAs(t, st, first, answers, "jo")
	installed := find(t, first, "file", "roles/builder.md").File.To
	// The yard changes the role and the flow, and the pack moves neither.
	const byHand = "the builder role, as the yard has it\n"
	if err := os.WriteFile(installed, []byte(byHand), 0o644); err != nil {
		t.Fatal(err)
	}
	yardEdit(t, st, "starter.default", func(f *store.Flow) {
		f.Transitions["backlog"] = append(f.Transitions["backlog"], "triage")
		f.Transitions["triage"] = []string{"new"}
	})
	p := load(t, dir)
	p.Dir = "embedded in yardr test"
	plan := build(t, st, p, o)
	if find(t, plan, "file", "roles/builder.md").Action != pack.Differs || find(t, plan, "flow", "starter.default").Action != pack.Differs {
		t.Fatalf("the plan differs %v, want the role and the flow", actions(plan, pack.Differs))
	}
	setPlan(plan)

	const role, script = "roles/builder.md", "scripts/merge-local"
	scriptPath := find(t, first, "file", script).File.To
	const scriptByHand = "#!/bin/sh\necho by hand\n"
	if err := os.WriteFile(scriptPath, []byte(scriptByHand), 0o755); err != nil {
		t.Fatal(err)
	}
	plan = build(t, st, p, o)
	setPlan(plan)

	for _, rep := range [][]string{{role}, {script}, {role, script}} {
		before := head(t, st)
		res, err := pack.Apply(dctx, st, plan, pack.ApplyOptions{Answers: answered(t, plan, answers), Actor: "yardmaster", Replace: rep})
		if res != nil || err == nil || !strings.HasPrefix(err.Error(), "nothing was changed: ") {
			t.Fatalf("a delegated replace of %v = %+v, %v, want it refused, nothing changed", rep, res, err)
		}
		sentences := strings.Split(strings.TrimPrefix(err.Error(), "nothing was changed: "), "; ")
		if len(sentences) != len(rep) {
			t.Fatalf("a delegated replace of %v = %v, want a sentence for each name", rep, err)
		}
		for i, name := range rep {
			if !strings.HasPrefix(sentences[i], "--replace "+name+": a delegated apply replaces nothing") || !strings.Contains(sentences[i], "the operator's, on a line apply card") {
				t.Errorf("the sentence for %s = %q, want it to say a delegated apply replaces nothing, and where the operator replaces", name, sentences[i])
			}
		}
		if _, err := st.Delegation(ctx, 1, "jo"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("a refused replace of %v left a delegated record: %v", rep, err)
		}
		if got := kinds(t, st, before); len(got) != 0 {
			t.Errorf("a refused replace of %v logged %v", rep, got)
		}
		if data, err := os.ReadFile(installed); err != nil || string(data) != byHand {
			t.Fatalf("a refused replace of %v changed the role: %q, %v", rep, data, err)
		}
		if data, err := os.ReadFile(scriptPath); err != nil || string(data) != scriptByHand {
			t.Fatalf("a refused replace of %v changed the script: %q, %v", rep, data, err)
		}
	}

	// The operator's own apply of the same plan, with no delegation, replaces
	// both: it is the delegation that refuses, not the replace.
	res, err := pack.Apply(ctx, st, plan, pack.ApplyOptions{Answers: answered(t, plan, answers), Actor: "jo", Replace: []string{role, script}})
	if err != nil || res.Changed != 2 {
		t.Fatalf("the operator's replace of both = %+v, %v, want both changed", res, err)
	}
	if data, err := os.ReadFile(installed); err != nil || string(data) == byHand {
		t.Errorf("the role after the operator's replace = %q, %v, want the pack's", data, err)
	}
	if data, err := os.ReadFile(scriptPath); err != nil || string(data) == scriptByHand {
		t.Errorf("the script after the operator's replace = %q, %v, want the pack's", data, err)
	}
}
