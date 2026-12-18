package pack_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/packs"
)

// pageFrame is a frame that meets the contract: its title block is its <h1>
// on line 8, its content on line 9. The braces in its script are its own.
const pageFrame = `<!DOCTYPE html>
<html>
<head>
<title>untitled</title>
<script>const who = "{{operator}}", other = "{{nope}}"; if (who) { go() }</script>
</head>
<body>
<h1><!--yardr:title--></h1>
<!--yardr:content-->
</body>
</html>
`

// kindFrame is pageFrame as the frame of a deck or a board: its head says its
// kind, as the head of each page made in it must.
func kindFrame(kind string) string {
	return strings.Replace(pageFrame, "<title>untitled</title>\n", "<title>untitled</title>\n<meta name=\"yardr:kind\" content=\""+kind+"\">\n", 1)
}

// frameText is the frame of kind in the pack called name: its title says
// which pack, and a deck's or a board's says its kind.
func frameText(name, kind string) string {
	if kind == pack.FrameKindPage {
		return frameVariant(name)
	}
	return strings.Replace(kindFrame(kind), "untitled", name, 1)
}

// kindsFiles are the files of a pack for API 18 called name that brings the
// frames of kinds, each in frames/<kind>.html.
func kindsFiles(name string, kinds ...string) map[string]string {
	yaml := "name: " + name + "\napi: 18\nframes:\n"
	files := map[string]string{}
	for _, kind := range kinds {
		yaml += "  " + kind + ": frames/" + kind + ".html\n"
		files["frames/"+kind+".html"] = frameText(name, kind)
	}
	files["pack.yaml"] = yaml
	return files
}

func framePack(t *testing.T, yaml, frame string) string {
	t.Helper()
	return writePack(t, map[string]string{"pack.yaml": yaml, "frames/page.html": frame})
}

// A pack's frame is copied as it stands: nothing is filled in it, it is not
// made executable since it is no program, and the plan names it and runs
// nothing. The digest pins it, the record keeps the bytes' sum, a second
// import changes nothing, a hand edit is refused, and a frame the pack drops
// is reported, and removed only when asked.
func TestAPageFrameIsCopiedAsItStandsAndRecorded(t *testing.T) {
	st, o := yard(t)
	const yaml = "name: framed\napi: 4\nframe: frames/page.html\n"
	dir := framePack(t, yaml, pageFrame)
	installed := filepath.Join(config.At(o.Home).Pack("framed"), "frames", "page.html")
	wantSum := sha256.Sum256([]byte(pageFrame))

	p := load(t, dir)
	if p.API != 4 || p.Frame == nil || *p.Frame != (pack.FrameFile{File: "frames/page.html", Bytes: len(pageFrame)}) || !slices.Equal(p.Files(), []string{"frames/page.html"}) {
		t.Fatalf("pack = api %d, frame %+v, files %v", p.API, p.Frame, p.Files())
	}
	if p.Filled("frames/page.html") {
		t.Error("the import would fill placeholders in the frame")
	}
	plan := build(t, st, p, o)
	if plan.Frame == nil || *plan.Frame != *p.Frame || plan.Programs == nil || len(plan.Programs) != 0 {
		t.Fatalf("plan frame %+v, programs %#v: want the frame named and no program", plan.Frame, plan.Programs)
	}
	if want := recordsDigest(map[string]string{"pack.yaml": yaml, "frames/page.html": pageFrame}); plan.Digest != want {
		t.Errorf("digest = %s, want %s: pack.yaml and the frame", plan.Digest, want)
	}
	f := find(t, plan, "file", "frames/page.html")
	if f.Action != pack.Create || f.File.Mode != "0644" || f.File.Fill || f.File.To != installed || f.File.SHA256 != hex.EncodeToString(wantSum[:]) {
		t.Fatalf("the frame's file object = %+v %+v", f, f.File)
	}

	res := apply(t, st, plan, nil)
	if res.Created != 1 || !res.Recorded {
		t.Fatalf("first import = %+v", res)
	}
	if text, err := os.ReadFile(installed); err != nil || string(text) != pageFrame {
		t.Fatalf("installed frame = %q, %v: want the frame byte for byte", text, err)
	}
	if info, err := os.Stat(installed); err != nil || info.Mode().Perm() != 0o644 {
		t.Fatalf("installed frame: %v %v, want mode 0644 and no executable bit", info, err)
	}
	rec := record(t, st)
	if !slices.ContainsFunc(rec.Objects, func(po store.PackObject) bool {
		return po.Kind == "file" && po.Name == installed && po.SHA256 == ""
	}) {
		t.Fatalf("record objects = %+v, want the frame's file with no sha256", rec.Objects)
	}
	_ = wantSum

	// Again, with nothing changed.
	before := head(t, st)
	plan = build(t, st, load(t, dir), o)
	if got := actions(plan, pack.Unchanged); !slices.Equal(got, []string{"file frames/page.html"}) {
		t.Fatalf("second plan unchanged = %v", got)
	}
	if res = apply(t, st, plan, nil); res.Wrote() || res.Recorded {
		t.Fatalf("second import = %+v", res)
	}
	if got := kinds(t, st, before); !slices.Equal(got, []string{"pack_unchanged"}) {
		t.Fatalf("the second import logged %v, want pack_unchanged alone", got)
	}

	// A copy edited in the yard differs and is left alone until --replace.
	if err := os.WriteFile(installed, []byte("edited in the yard\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	plan = build(t, st, load(t, dir), o)
	if f := find(t, plan, "file", "frames/page.html"); f.Action != pack.Differs {
		t.Fatalf("frame after a hand edit = %+v, want differs", f)
	}
	if res, err := pack.Apply(ctx, st, plan, pack.ApplyOptions{Actor: "me"}); err != nil || res.Wrote() || res.Differs != 1 {
		t.Fatalf("applying over a differing frame: %+v, %v", res, err)
	}
	if res, err := pack.Apply(ctx, st, plan, pack.ApplyOptions{Actor: "me", Replace: []string{"frames/page.html"}}); err != nil || res.Changed != 1 {
		t.Fatalf("told to replace: %+v, %v", res, err)
	}

	// The pack drops its frame: nothing is dropped or removed from disk.
	edit(t, dir, "frame: frames/page.html\n", "")
	plan = build(t, st, load(t, dir), o)
	if plan.Frame != nil {
		t.Errorf("a pack without the key has plan frame %+v", plan.Frame)
	}
	if got := actions(plan, pack.Dropped); len(got) != 0 {
		t.Fatalf("dropped = %v, want none", got)
	}
	apply(t, st, plan, nil)
	if _, err := os.Stat(installed); err != nil {
		t.Fatalf("the frame was removed: %v", err)
	}
}

// A frame is no declaration and none of its programs, which an import reads
// and runs: naming either as the frame is refused with both names.
func TestAFrameIsNoDeclarationFile(t *testing.T) {
	t.Parallel()
	const decl = "name: acme\nbase: https://acme.test\ncredential: { env: ACME_TOKEN }\ncalls:\n  ping:\n    kind: read\n    run: [acme/run, ping]\n"
	for _, c := range []struct{ name, frame, what string }{
		{"a declaration", "acme.yaml", "the declaration of source acme"},
		{"a program of a declaration", "acme/run", "a program of the declaration of source acme"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := writePack(t, map[string]string{
				"pack.yaml": "name: acme-flow\napi: 4\nsources:\n  acme:\n    declaration: acme.yaml\nframe: " + c.frame + "\n",
				"acme.yaml": decl, "acme/run": pageFrame,
			})
			_, err := pack.LoadDir(dir)
			var errs pack.Errors
			if !errors.As(err, &errs) {
				t.Fatalf("err = %v, want the pack's errors", err)
			}
			want := filepath.Join(dir, "pack.yaml")
			if !slices.ContainsFunc(errs, func(e pack.Error) bool {
				return e.File == want && e.Line == 6 && e.Key == "frame" && strings.Contains(e.Msg, "frame "+c.frame+" is also "+c.what)
			}) {
				t.Fatalf("no error at pack.yaml:6 frame naming both:\n%v", errs)
			}
		})
	}
}

// A frame may hold 256 KiB, whatever its own bytes are, and not a byte more:
// it is copied into every page made under it.
func TestAFrameMayHoldMaxFrameBytes(t *testing.T) {
	t.Parallel()
	padded := func(n int) string {
		frame := strings.Replace(pageFrame, "<script>", "<style>"+strings.Repeat("a", n-len(pageFrame)-len("<style></style>\n"))+"</style>\n<script>", 1)
		if len(frame) != n {
			t.Fatalf("frame is %d bytes, want %d", len(frame), n)
		}
		return frame
	}
	const yaml = "name: framed\napi: 4\nframe: frames/page.html\n"
	if p, err := pack.LoadDir(framePack(t, yaml, padded(pack.MaxFrame))); err != nil || p.Frame.Bytes != pack.MaxFrame {
		t.Fatalf("a frame of %d bytes: %v", pack.MaxFrame, err)
	}
	_, err := pack.LoadDir(framePack(t, yaml, padded(pack.MaxFrame+1)))
	if want := fmt.Sprintf("frame frames/page.html holds %d bytes: at most %d", pack.MaxFrame+1, pack.MaxFrame); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("a frame of %d bytes: %v, want %q", pack.MaxFrame+1, err, want)
	}
}

// frameVariant is pageFrame with another document title, so two packs'
// frames differ byte for byte and sum for sum.
func frameVariant(name string) string { return strings.Replace(pageFrame, "untitled", name, 1) }

// framedDir writes a frame-only pack of the name, carrying frameVariant(name).
func framedDir(t *testing.T, name string) string {
	t.Helper()
	return framePack(t, "name: "+name+"\napi: 4\nframe: frames/page.html\n", frameVariant(name))
}

// recordOf is the yard's record of packName in depot ("" for the yard).
func recordOf(t *testing.T, st store.API, packName, depot string) store.PackImport {
	t.Helper()
	recs, err := st.Packs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Pack == packName && r.Depot == depot {
			return r
		}
	}
	t.Fatalf("no record of %s in %q; records = %+v", packName, depot, recs)
	return store.PackImport{}
}

// resolve is the frame depot's pages would be made in.
func resolve(t *testing.T, st store.API, home, depot string) pack.ResolvedFrame {
	t.Helper()
	f, err := pack.FrameFor(ctx, st, home, depot, pack.FrameKindPage)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func sumOf(text string) string {
	s := sha256.Sum256([]byte(text))
	return hex.EncodeToString(s[:])
}

// Resolution takes the depot's active frame over the yard's over the
// embedded default, and a scope with no depot (a bead with none, a mail
// page) takes the yard's over the default. The sum frameFor returns is of
// the bytes it read: a hand-edited installed frame is used as it stands,
// so its sum moves away from the sum the import recorded on the pack
// object, which stays the checked and imported one.
func TestFrameForResolvesDepotThenYardThenDefault(t *testing.T) {
	st, o := yard(t)
	embedded, err := fs.ReadFile(packs.FS, packs.PageFrame+"/frames/page.html")
	if err != nil {
		t.Fatal(err)
	}

	// Nothing imported: the embedded default, read from the binary.
	for _, depot := range []string{"web", ""} {
		if f := resolve(t, st, o.Home, depot); f.Pack != packs.PageFrame || f.Path != "" || string(f.Bytes) != string(embedded) || f.SHA256 != sumOf(string(embedded)) {
			t.Fatalf("the default for %q = pack %s, path %q, %d bytes: want pageframe from the binary", depot, f.Pack, f.Path, len(f.Bytes))
		}
	}

	// A frame-only pack applied with no depot is the yard's frame.
	yardOpts := pack.Options{Home: o.Home}
	apply(t, st, build(t, st, load(t, framedDir(t, "brand-yard")), yardOpts), nil)
	yardInstalled := filepath.Join(config.At(o.Home).Pack("brand-yard"), "frames", "page.html")
	if rec := recordOf(t, st, "brand-yard", ""); rec.Frame != yardInstalled || !rec.FrameActive {
		t.Fatalf("the yard's record = frame %q, active %v", rec.Frame, rec.FrameActive)
	}
	for _, depot := range []string{"web", ""} {
		if f := resolve(t, st, o.Home, depot); f.Pack != "brand-yard" || f.Path != yardInstalled || f.SHA256 != sumOf(frameVariant("brand-yard")) {
			t.Fatalf("the yard's frame for %q = %+v", depot, f)
		}
	}

	// A frame pack applied into the depot is the depot's, and the yard's
	// choice is untouched.
	apply(t, st, build(t, st, load(t, framedDir(t, "brand-a")), o), nil)
	installed := filepath.Join(config.At(o.Home).Pack("brand-a"), "frames", "page.html")
	if rec := recordOf(t, st, "brand-a", "web"); rec.Frame != installed || !rec.FrameActive {
		t.Fatalf("brand-a's record = frame %q, active %v", rec.Frame, rec.FrameActive)
	}
	if rec := recordOf(t, st, "brand-yard", ""); !rec.FrameActive {
		t.Fatalf("the yard's record lost its choice: %+v", rec)
	}
	if f := resolve(t, st, o.Home, "web"); f.Pack != "brand-a" || f.Path != installed {
		t.Fatalf("web's frame = %+v, want brand-a's", f)
	}
	if f := resolve(t, st, o.Home, ""); f.Pack != "brand-yard" {
		t.Fatalf("the yard's frame = %+v, want brand-yard's still", f)
	}

	// Edited by hand in the yard: used as it stands, under the sum of the
	// bytes read; the record holds the file's name and no sum.
	edited := frameVariant("edited by hand")
	if err := os.WriteFile(installed, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if f := resolve(t, st, o.Home, "web"); f.SHA256 != sumOf(edited) || string(f.Bytes) != edited {
		t.Fatalf("the edited frame resolved to %q: want the edited bytes and their sum", f.SHA256)
	}
	rec := recordOf(t, st, "brand-a", "web")
	if !slices.ContainsFunc(rec.Objects, func(po store.PackObject) bool {
		return po.Kind == "file" && po.Name == installed && po.SHA256 == ""
	}) {
		t.Fatalf("the record's objects = %+v, want the frame file with no sha256", rec.Objects)
	}
}

// A record names its frame by an absolute path, and any Admin caller of
// the socket (a crew member's pane among them) can write one: resolution
// reads a frame only inside its pack's installed directory, so a record
// naming another file, by its path, by a pack name that climbs out, or by a
// symlink in the pack's directory, is refused and the file's bytes never
// reach a page.
func TestFrameForReadsOnlyInsideThePacksDirectory(t *testing.T) {
	st, o := yard(t)
	secret := filepath.Join(t.TempDir(), "secret")
	if err := os.WriteFile(secret, []byte("a key"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := config.At(o.Home).Pack("brand-a")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(dir, "page.html")); err != nil {
		t.Fatal(err)
	}
	for _, rec := range []store.PackImport{
		{Pack: "brand-a", Depot: "web", Frame: secret, FrameActive: true},
		{Pack: "brand-a", Depot: "web", Frame: filepath.Join(dir, "..", "..", "..", secret), FrameActive: true},
		{Pack: "../../" + filepath.Base(filepath.Dir(secret)), Depot: "web", Frame: secret, FrameActive: true},
		{Pack: "brand-a", Depot: "web", Frame: filepath.Join(dir, "page.html"), FrameActive: true},
	} {
		if _, err := st.RecordPack(ctx, rec, true, "me"); err != nil {
			t.Fatal(err)
		}
		f, err := pack.FrameFor(ctx, st, o.Home, "web", pack.FrameKindPage)
		if err == nil || strings.Contains(string(f.Bytes), "a key") {
			t.Fatalf("pack %q, frame %q resolved to %q, %v: want it refused", rec.Pack, rec.Frame, f.Bytes, err)
		}
	}
}

// Applying a second frame pack into a depot that already has an active frame
// does not displace the standing frame: brand-a stays active, brand-b installs
// its file inactive, and re-applying brand-a stays pack_unchanged.
func TestExistingActiveFrameIsNotDisplaced(t *testing.T) {
	st, o := yard(t)
	dirA, dirB := framedDir(t, "brand-a"), framedDir(t, "brand-b")

	plan := build(t, st, load(t, dirA), o)
	if want := "frame: depot web would use brand-a's frame (was pageframe's)"; plan.FrameUse != want {
		t.Fatalf("the first plan's frame line = %q, want %q", plan.FrameUse, want)
	}
	apply(t, st, plan, nil)

	planB := build(t, st, load(t, dirB), o)
	if planB.FrameUse != "" {
		t.Fatalf("brand-b plan has FrameUse %q while brand-a is active", planB.FrameUse)
	}
	apply(t, st, planB, nil)
	if rec := recordOf(t, st, "brand-a", "web"); !rec.FrameActive {
		t.Fatalf("brand-a lost its active frame after brand-b: %+v", rec)
	}
	if rec := recordOf(t, st, "brand-b", "web"); rec.FrameActive {
		t.Fatalf("brand-b became active over brand-a: %+v", rec)
	}
	if f := resolve(t, st, o.Home, "web"); f.Pack != "brand-a" {
		t.Fatalf("web's frame = %s, want brand-a", f.Pack)
	}

	// The already-active pack again: nothing moves, nothing is written.
	before := head(t, st)
	plan = build(t, st, load(t, dirA), o)
	if plan.FrameUse != "" {
		t.Fatalf("the active pack's plan has a frame line %q", plan.FrameUse)
	}
	if res := apply(t, st, plan, nil); res.Wrote() || res.Recorded || res.FrameMoved {
		t.Fatalf("re-applying the active pack = %+v", res)
	}
	if got := kinds(t, st, before); !slices.Equal(got, []string{"pack_unchanged"}) {
		t.Fatalf("the second re-apply logged %v, want pack_unchanged alone", got)
	}
}

// Applying a pack without a frame changes no scope's choice, and the pack
// that was the choice stays it.
func TestApplyingAPackWithoutAFrameChangesNoSelection(t *testing.T) {
	st, o := yard(t)
	apply(t, st, build(t, st, load(t, framedDir(t, "brand-a")), o), nil)

	plain := writePack(t, map[string]string{"pack.yaml": "name: plain\napi: 4\n"})
	plan := build(t, st, load(t, plain), o)
	if plan.Frame != nil || plan.FrameUse != "" {
		t.Fatalf("a frame-less pack's plan = frame %+v, line %q", plan.Frame, plan.FrameUse)
	}
	apply(t, st, plan, nil)
	if rec := recordOf(t, st, "plain", "web"); rec.Frame != "" || rec.FrameActive {
		t.Fatalf("the frame-less record = frame %q, active %v", rec.Frame, rec.FrameActive)
	}
	if f := resolve(t, st, o.Home, "web"); f.Pack != "brand-a" {
		t.Fatalf("web's frame = %s, want brand-a still", f.Pack)
	}
}

// When the active pack is next imported without a frame, its scope falls
// back a step and no other pack is promoted: brand-a is active in the depot
// while brand-b is inactive, brand-a drops its frame, and the depot takes the
// yard's frame, with brand-b inactive still.
func TestDroppingTheActiveFrameFallsBackWithNoPromotion(t *testing.T) {
	st, o := yard(t)
	apply(t, st, build(t, st, load(t, framedDir(t, "brand-yard")), pack.Options{Home: o.Home}), nil)
	dirA := framedDir(t, "brand-a")
	apply(t, st, build(t, st, load(t, dirA), o), nil)
	apply(t, st, build(t, st, load(t, framedDir(t, "brand-b")), o), nil)
	if f := resolve(t, st, o.Home, "web"); f.Pack != "brand-a" {
		t.Fatalf("web's frame = %s, want brand-a", f.Pack)
	}

	edit(t, dirA, "frame: frames/page.html\n", "")
	plan := build(t, st, load(t, dirA), o)
	if got := actions(plan, pack.Dropped); len(got) != 0 {
		t.Fatalf("dropped = %v, want none", got)
	}
	apply(t, st, plan, nil)
	if rec := recordOf(t, st, "brand-a", "web"); rec.Frame != "" || rec.FrameActive {
		t.Fatalf("brand-a's record after the drop = frame %q, active %v", rec.Frame, rec.FrameActive)
	}
	if rec := recordOf(t, st, "brand-b", "web"); rec.FrameActive {
		t.Fatalf("brand-b was promoted by brand-a's drop: %+v", rec)
	}
	if f := resolve(t, st, o.Home, "web"); f.Pack != "brand-yard" {
		t.Fatalf("web's frame after the drop = %s, want the yard's brand-yard", f.Pack)
	}
}

// Replacing a changed frame file under the same name updates the one
// installed copy every scope that names it reads, and removing a shared
// frame recreates it for every scope.
func TestAChangedFramePackServesEveryScopeThatNamesIt(t *testing.T) {
	st, o := yard(t)
	if err := st.PutDepot(ctx, store.Depot{Name: "site", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	site := pack.Options{Depot: "site", Home: o.Home}
	dir := framedDir(t, "brand")
	installed := filepath.Join(config.At(o.Home).Pack("brand"), "frames", "page.html")
	apply(t, st, build(t, st, load(t, dir), o), nil)
	apply(t, st, build(t, st, load(t, dir), site), nil)
	apply(t, st, build(t, st, load(t, dir), pack.Options{Home: o.Home}), nil)

	if err := os.WriteFile(filepath.Join(dir, "frames", "page.html"), []byte(frameVariant("brand v2")), 0o644); err != nil {
		t.Fatal(err)
	}
	plan := build(t, st, load(t, dir), o)
	if f := find(t, plan, "file", "frames/page.html"); f.Action != pack.Differs {
		t.Fatalf("the changed frame = %+v, want differs", f)
	}
	if plan.FrameUse != "" {
		t.Fatalf("brand is already web's choice, and its plan has a frame line %q", plan.FrameUse)
	}
	// Without --replace, the yard's copy stands.
	if res := apply(t, st, plan, nil); res.Wrote() || res.Differs != 1 {
		t.Fatalf("apply without --replace = %+v", res)
	}
	if res, err := pack.Apply(ctx, st, plan, pack.ApplyOptions{Actor: "me", Replace: []string{"frames/page.html"}}); err != nil || res.Changed != 1 {
		t.Fatalf("replace frame = %+v, %v", res, err)
	}
	if text, err := os.ReadFile(installed); err != nil || string(text) != frameVariant("brand v2") {
		t.Fatalf("the installed copy = %q, %v: want the changed frame", text, err)
	}
	for _, depot := range []string{"site", ""} {
		if f := resolve(t, st, o.Home, depot); f.SHA256 != sumOf(frameVariant("brand v2")) {
			t.Fatalf("%q reads frame %s, want the changed copy's sum", depot, f.SHA256)
		}
	}

	// Moving the frame key to a new path creates it and leaves the old file.
	newRel := "frames/another.html"
	newInstalled := filepath.Join(config.At(o.Home).Pack("brand"), filepath.FromSlash(newRel))
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(newRel)), []byte(frameVariant("brand v3")), 0o644); err != nil {
		t.Fatal(err)
	}
	edit(t, dir, "frame: frames/page.html\n", "frame: "+newRel+"\n")
	plan = build(t, st, load(t, dir), o)
	if f := find(t, plan, "file", newRel); f.Action != pack.Create {
		t.Fatalf("the new frame path = %+v, want a create", f)
	}
	if len(plan.FrameShared) != 0 {
		t.Fatalf("the new path is not used by site or the yard, but shared scopes = %v", plan.FrameShared)
	}
	apply(t, st, plan, nil)
	apply(t, st, build(t, st, load(t, dir), site), nil)
	apply(t, st, build(t, st, load(t, dir), pack.Options{Home: o.Home}), nil)

	// If the shared installed file has gone missing, restoring it is a create
	// and names the other scopes that read it.
	if err := os.Remove(newInstalled); err != nil {
		t.Fatal(err)
	}
	plan = build(t, st, load(t, dir), o)
	if f := find(t, plan, "file", newRel); f.Action != pack.Create {
		t.Fatalf("the missing shared frame = %+v, want a create", f)
	}
	if !slices.Equal(plan.FrameShared, []string{"depot site", "the yard"}) {
		t.Fatalf("restoring the shared frame names %v, want depot site and the yard", plan.FrameShared)
	}
	apply(t, st, plan, nil)
	for _, depot := range []string{"web", "site", ""} {
		if f := resolve(t, st, o.Home, depot); f.SHA256 != sumOf(frameVariant("brand v3")) {
			t.Fatalf("%q reads frame %s, want the restored copy's sum", depot, f.SHA256)
		}
	}
}

// A frame-only pack applies with no depot and records a yard record; a
// frame beside anything of a depot's own is no frame-only pack and takes
// a depot, and a pack of kind source carries no frame at all.
func TestAFrameOnlyPackAppliesToTheYard(t *testing.T) {
	st, o := yard(t)
	dir := framedDir(t, "brand-yard")
	p := load(t, dir)
	if !p.FrameOnly() || !p.YardWide() {
		t.Fatalf("a frame alone: FrameOnly %v, YardWide %v, want both", p.FrameOnly(), p.YardWide())
	}
	yardOpts := pack.Options{Home: o.Home}
	plan := build(t, st, p, yardOpts)
	if want := "frame: the yard would use brand-yard's frame (was pageframe's)"; plan.FrameUse != want {
		t.Fatalf("the yard plan's frame line = %q, want %q", plan.FrameUse, want)
	}
	if f := find(t, plan, "file", "frames/page.html"); f.Action != pack.Create || f.File.Mode != "0644" || f.File.Fill {
		t.Fatalf("the yard's frame object = %+v %+v, want a plain 0644 copy", f, f.File)
	}
	apply(t, st, plan, nil)
	installed := filepath.Join(config.At(o.Home).Pack("brand-yard"), "frames", "page.html")
	if text, err := os.ReadFile(installed); err != nil || string(text) != frameVariant("brand-yard") {
		t.Fatalf("the yard's installed frame = %q, %v", text, err)
	}
	if rec := recordOf(t, st, "brand-yard", ""); rec.Frame != installed || !rec.FrameActive {
		t.Fatalf("the yard's record = frame %q, active %v", rec.Frame, rec.FrameActive)
	}
	if f := resolve(t, st, o.Home, ""); f.Pack != "brand-yard" || f.Path != installed {
		t.Fatalf("the yard's frame = %+v", f)
	}

	// A frame beside a group is applied per depot, not to the yard.
	busy := writePack(t, map[string]string{
		"pack.yaml":        "name: busy\napi: 4\nframe: frames/page.html\ngroups:\n  builders: { agent: roles/builders.md }\n",
		"frames/page.html": pageFrame, "roles/builders.md": "# Builders\n",
	})
	if p := load(t, busy); p.FrameOnly() {
		t.Fatal("a frame beside a group is a frame-only pack")
	}
	if _, err := pack.Build(ctx, st, load(t, busy), yardOpts); err == nil || !strings.Contains(err.Error(), "plan it with --depot <depot>") {
		t.Fatalf("building a frame beside a group with no depot: %v", err)
	}

	// A pack of kind source carries sources alone, frame included.
	const decl = "name: acme\nbase: https://acme.test\ncredential: { env: ACME_TOKEN }\ncalls:\n  ping:\n    kind: read\n    run: [acme/run, ping]\n"
	source := writePack(t, map[string]string{
		"pack.yaml": "name: acme-flow\napi: 4\nkind: source\nsources:\n  acme:\n    declaration: acme.yaml\nframe: frames/page.html\n",
		"acme.yaml": decl, "acme/run": "#!/bin/sh\n", "frames/page.html": pageFrame,
	})
	if _, err := pack.LoadDir(source); err == nil || !strings.Contains(err.Error(), "a connector carries sources alone, and no frame") {
		t.Fatalf("a source pack with a frame: %v", err)
	}
}

// A line may bring a frame for each kind of page (frames:, API 18). Each file
// is copied as the page frame is, as it stands, pinned by the digest and never
// filled in, and the record names every installed copy: the page's as it
// always has, the deck's and the board's beside it by kind. Each kind then
// resolves to its own file, a hand edit that takes the kind out of a deck
// frame is refused where a page is dressed, and the record of a line that
// names a page frame alone is what an API 4 import has always written.
func TestAFramePerKindIsCopiedAndRecorded(t *testing.T) {
	st, o := yard(t)
	files := kindsFiles("kinds", "page", "deck", "board")
	dir := writePack(t, files)
	install := config.At(o.Home).Pack("kinds")
	installed := func(kind string) string { return filepath.Join(install, "frames", kind+".html") }

	p := load(t, dir)
	if p.API != 18 || p.Frame == nil || p.Frame.File != "frames/page.html" || len(p.Frames) != 2 ||
		*p.Frames["deck"] != (pack.FrameFile{File: "frames/deck.html", Bytes: len(files["frames/deck.html"])}) ||
		*p.Frames["board"] != (pack.FrameFile{File: "frames/board.html", Bytes: len(files["frames/board.html"])}) {
		t.Fatalf("pack = api %d, frame %+v, frames %+v", p.API, p.Frame, p.Frames)
	}
	if want := []string{"frames/board.html", "frames/deck.html", "frames/page.html"}; !slices.Equal(p.Files(), want) {
		t.Fatalf("files = %v, want %v", p.Files(), want)
	}
	plan := build(t, st, p, o)
	if plan.Frame == nil || len(plan.Frames) != 2 || plan.Programs == nil || len(plan.Programs) != 0 {
		t.Fatalf("plan frame %+v, frames %+v, programs %#v: want each frame named and no program", plan.Frame, plan.Frames, plan.Programs)
	}
	if want := recordsDigest(files); plan.Digest != want {
		t.Errorf("digest = %s, want %s: pack.yaml and the three frames", plan.Digest, want)
	}
	for _, kind := range pack.FrameKinds {
		f := find(t, plan, "file", "frames/"+kind+".html")
		if f.Action != pack.Create || f.File.Mode != "0644" || f.File.Fill || f.File.To != installed(kind) {
			t.Errorf("the %s frame's file object = %+v %+v", kind, f, f.File)
		}
	}

	if res := apply(t, st, plan, nil); res.Created != 3 || !res.Recorded {
		t.Fatalf("first import = %+v", res)
	}
	rec := recordOf(t, st, "kinds", "web")
	if want := map[string]string{"deck": installed("deck"), "board": installed("board")}; rec.Frame != installed("page") || !maps.Equal(rec.Frames, want) || !rec.FrameActive {
		t.Fatalf("the record = frame %q, frames %v, active %v, want the page's alone in Frame and the others by kind", rec.Frame, rec.Frames, rec.FrameActive)
	}
	for _, kind := range pack.FrameKinds {
		text := frameText("kinds", kind)
		if f, err := pack.FrameFor(ctx, st, o.Home, "web", kind); err != nil || f.Pack != "kinds" || f.Chosen != "depot" || f.Kind != kind ||
			f.Path != installed(kind) || f.File != "frames/"+kind+".html" || string(f.Bytes) != text || f.SHA256 != sumOf(text) {
			t.Errorf("the %s frame for web = %+v, %v", kind, f, err)
		}
	}

	// Again, with nothing changed.
	before := head(t, st)
	plan = build(t, st, load(t, dir), o)
	if got := slices.Sorted(slices.Values(actions(plan, pack.Unchanged))); !slices.Equal(got, []string{"file frames/board.html", "file frames/deck.html", "file frames/page.html"}) {
		t.Fatalf("second plan unchanged = %v", got)
	}
	if res := apply(t, st, plan, nil); res.Wrote() || res.Recorded {
		t.Fatalf("second import = %+v", res)
	}
	if got := kinds(t, st, before); !slices.Equal(got, []string{"pack_unchanged"}) {
		t.Fatalf("the second import logged %v, want pack_unchanged alone", got)
	}

	// An installed deck frame whose kind a hand took out is used as it stands,
	// as any hand edit is, and refused where a page is dressed in it.
	if err := os.WriteFile(installed("deck"), []byte(frameVariant("kinds")), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := pack.FrameFor(ctx, st, o.Home, "web", pack.FrameKindDeck)
	if err != nil || string(f.Bytes) != frameVariant("kinds") {
		t.Fatalf("the edited deck frame = %q, %v: want it as it stands", f.Bytes, err)
	}
	if got, err := pack.Dress(f, []byte("<p>hi</p>"), "T"); err == nil || !strings.Contains(err.Error(), `does not say it is a deck`) || len(got) != 0 {
		t.Fatalf("Dress in the edited deck frame = %d bytes, %v: want a refusal naming the kind", len(got), err)
	}
	if got := pack.FrameProblems(f.Bytes, pack.FrameKindDeck); len(got) != 1 || !strings.Contains(got[0], `<meta name="yardr:kind" content="deck">`) {
		t.Errorf("the edited deck frame's problems = %q, want the missing meta line", got)
	}
	if got := pack.FrameProblems(f.Bytes, pack.FrameKindPage); len(got) != 0 {
		t.Errorf("the same bytes as a page frame have problems %q", got)
	}

	// A line that names a page frame alone writes the record it always has:
	// a frame, no frames.
	apply(t, st, build(t, st, load(t, framedDir(t, "brand-a")), pack.Options{Home: o.Home}), nil)
	if rec := recordOf(t, st, "brand-a", ""); rec.Frame == "" || rec.Frames != nil {
		t.Errorf("the record of a line with frame: = frame %q, frames %v", rec.Frame, rec.Frames)
	}
}

// Each kind resolves on its own, by the three steps: the depot's line, then
// the yard's, then the default line. A line that names the page frame alone,
// as an API 4 line does, brings no deck, so a deck made under it comes from
// the next step down, and the last step is the default line, here one the
// test stands in, since the embedded default gains its decks and boards in
// the changes that write them.
func TestFrameForResolvesEachKindOnItsOwn(t *testing.T) {
	st, o := yard(t)
	defaults := fstest.MapFS{
		"line.yaml":        {Data: []byte(kindsFiles("standin", "page", "deck")["pack.yaml"])},
		"frames/page.html": {Data: []byte(frameText("standin", "page"))},
		"frames/deck.html": {Data: []byte(frameText("standin", "deck"))},
	}
	in := func(depot, kind string) (pack.ResolvedFrame, error) {
		return pack.FrameForIn(ctx, st, o.Home, depot, kind, defaults)
	}
	// want is what depot's pages of kind are made in: the pack, the step that
	// chose it and the file.
	want := func(depot, kind, packName, chosen string) {
		t.Helper()
		f, err := in(depot, kind)
		text := frameText(packName, kind)
		if err != nil || f.Pack != packName || f.Chosen != chosen || f.Kind != kind || string(f.Bytes) != text || f.SHA256 != sumOf(text) {
			t.Errorf("the %s frame for %q = %+v, %v, want %s's, chosen at %s", kind, depot, f, err, packName, chosen)
		}
	}

	// Nothing imported: the default line's frame of each kind it has, and no
	// frame of a kind it has not.
	for _, depot := range []string{"web", ""} {
		want(depot, "page", "standin", "default")
		want(depot, "deck", "standin", "default")
		_, err := in(depot, "board")
		if wantMsg := "no board frame applies: the depot's line and the yard's bring none, and the default line standin carries none"; err == nil || !strings.Contains(err.Error(), wantMsg) {
			t.Errorf("a board frame for %q = %v, want %q", depot, err, wantMsg)
		}
	}
	if _, err := in("web", "slides"); err == nil || !strings.Contains(err.Error(), `no frame is made for "slides": a frame is for one of page, deck, board`) {
		t.Errorf("a frame of a kind that is none = %v", err)
	}
	if _, err := in("web", ""); err == nil {
		t.Errorf("a frame of no kind resolved: the kind is asked for by name")
	}

	// The depot's line names the page frame alone (frame:, API 4): its pages
	// are made in it, and its decks in the default line's.
	apply(t, st, build(t, st, load(t, framedDir(t, "brand-a")), o), nil)
	want("web", "page", "brand-a", "depot")
	want("web", "deck", "standin", "default")
	want("", "page", "standin", "default")

	// The yard's line brings a page frame and a deck: it is the yard's, and
	// the depot's decks are the yard's while its pages stay its own.
	apply(t, st, build(t, st, load(t, writePack(t, kindsFiles("brand-yard", "page", "deck"))), pack.Options{Home: o.Home}), nil)
	want("web", "page", "brand-a", "depot")
	want("web", "deck", "brand-yard", "yard")
	want("", "page", "brand-yard", "yard")
	want("", "deck", "brand-yard", "yard")
	want("other", "deck", "brand-yard", "yard")

	// A line that brings a deck and no page frame, in a depot with no frame yet:
	// its decks are the depot's own, and its pages are the next step's.
	if err := st.PutDepot(ctx, store.Depot{Name: "docs", Base: "main"}, "me"); err != nil {
		t.Fatal(err)
	}
	apply(t, st, build(t, st, load(t, writePack(t, kindsFiles("brand-b", "deck"))), pack.Options{Depot: "docs", Home: o.Home}), nil)
	if rec := recordOf(t, st, "brand-b", "docs"); rec.Frame != "" || len(rec.Frames) != 1 || !rec.FrameActive {
		t.Fatalf("the record of a line with only a deck = frame %q, frames %v, active %v", rec.Frame, rec.Frames, rec.FrameActive)
	}
	want("docs", "deck", "brand-b", "depot")
	want("docs", "page", "brand-yard", "yard")
}
