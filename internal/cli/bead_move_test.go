package cli

import (
	"context"
	"errors"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
	"yardr.dev/yardr/internal/storetest"
)

// yardr bead done keeps the commit the bead's branch is at as the bead's tip,
// which the assembly holds the landing to. It is kept by the session working
// the bead, which the done itself releases, and by each stage in turn, so the
// key is what the last verdict saw. A report that finds no branch, or cannot
// read it, keeps none, so that only a bead reported done before tips were kept
// has no key; a failed read is said on stderr without holding the report up.
// A directory depot has no branches, and gets no key.
func TestBeadDoneRecordsTheBranchTip(t *testing.T) {
	t.Parallel()
	repo := scripttest.SeedRepo(t)
	st := storetest.New(t)
	ctx := context.Background()
	f, err := store.ParseFlow("new -> review on done\nreview -> security on done\nsecurity -> approved on done\napproved -> merged\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	f.Name = "pipe"
	if _, err := st.PutFlow(ctx, *f, "me"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []store.Depot{
		{Name: "yard", Path: repo, Base: "main"},
		{Name: "gone", Path: t.TempDir(), Base: "main"}, // no repository there
		{Name: "bare", Base: "main"},                    // no checkout at all
		{Name: "files", Path: t.TempDir(), Kind: store.DepotDir},
	} {
		if err := st.PutDepot(ctx, d, "me"); err != nil {
			t.Fatal(err)
		}
		if err := st.SetFlowPointer(ctx, d.Name, "", "pipe", "me"); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.PutGroup(ctx, store.Group{Name: "g", Runner: "fake", Limit: 3}, "me"); err != nil {
		t.Fatal(err)
	}
	for id, depot := range map[string]string{"yd-1": "yard", "yd-2": "yard", "yd-3": "gone", "yd-4": "bare", "yd-5": "files", "yd-6": "yard"} {
		if _, err := st.CreateBead(ctx, store.NewBead{ID: id, Title: id, Depot: depot, Stage: "new"}, "me"); err != nil {
			t.Fatal(err)
		}
	}
	a := testApp(t, st, newHomeDir(t))
	a.actor = "yardmaster"
	// done claims the bead's stage for a session, as dispatch does, and
	// reports from it, which releases the session. named adds the revision the
	// session read after its claim.
	done := func(id string, named bool) (stderr string) {
		t.Helper()
		b, err := st.GetBead(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		s, err := st.Claim(ctx, id, "g", b.Stage, "yard")
		if err != nil {
			t.Fatal(err)
		}
		yardEnv(t, st)["YARDR_SESSION"] = s.ID
		args := []string{"done", id}
		if named {
			if b, err = st.GetBead(ctx, id); err != nil {
				t.Fatal(err)
			}
			args = append(args, "--revision", b.Revision)
		}
		c := a.beadCmd()
		var errs strings.Builder
		c.SetErr(&errs)
		if out, err := run(t, c, args...); err != nil {
			t.Fatalf("done %s: %v\n%s", id, err, out)
		}
		return errs.String()
	}
	tip := func(id string) any {
		t.Helper()
		b, err := st.GetBead(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		return b.Metadata["tip"]
	}
	commit := func(msg string) string {
		t.Helper()
		gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", msg)
		return gitIn(t, repo, "rev-parse", "HEAD")
	}

	gitIn(t, repo, "checkout", "-q", "-b", "yard/yd-1")
	built := commit("built")
	if errs := done("yd-1", false); errs != "" || tip("yd-1") != built {
		t.Fatalf("the builder's done kept tip %v, want %s (stderr %q)", tip("yd-1"), built, errs)
	}
	// The reviewer commits a fix, and names the revision it read, which the
	// tip's write must not turn stale.
	reviewed := commit("review fix")
	if errs := done("yd-1", true); errs != "" || tip("yd-1") != reviewed {
		t.Fatalf("the reviewer's done kept tip %v, want %s (stderr %q)", tip("yd-1"), reviewed, errs)
	}
	// The next verdict finds nothing new to keep, and still keeps the last.
	if errs := done("yd-1", false); errs != "" || tip("yd-1") != reviewed {
		t.Fatalf("the security reviewer's done left tip %v, want %s (stderr %q)", tip("yd-1"), reviewed, errs)
	}
	got, err := st.GetBead(ctx, "yd-1")
	if err != nil || got.Stage != "approved" {
		t.Fatalf("bead = %+v, %v, want approved", got, err)
	}

	// The word is the one the assembly reads (contrib/assembly/merge-local).
	if errs := done("yd-2", false); errs != "" || tip("yd-2") != "none" {
		t.Fatalf("a bead with no branch got tip %v (stderr %q), want none", tip("yd-2"), errs)
	}
	if errs := done("yd-3", false); !strings.Contains(errs, "bead yd-3: the tip of its branch was not recorded") || tip("yd-3") != "none" {
		t.Fatalf("a branch that cannot be read: tip %v, stderr %q, want none and the warning", tip("yd-3"), errs)
	}
	if got, err := st.GetBead(ctx, "yd-3"); err != nil || got.Stage != "review" {
		t.Fatalf("bead = %+v, %v, want the done to stand", got, err)
	}
	if errs := done("yd-4", false); errs != "" || tip("yd-4") != "none" {
		t.Fatalf("a depot with no checkout: tip %v (stderr %q), want none", tip("yd-4"), errs)
	}
	if errs := done("yd-5", false); errs != "" || tip("yd-5") != nil {
		t.Fatalf("a directory depot got tip %v (stderr %q), want no key", tip("yd-5"), errs)
	}

	gitIn(t, repo, "checkout", "-q", "-b", "yard/yd-6")
	commit("tip write failure")
	b, err := st.GetBead(ctx, "yd-6")
	if err != nil {
		t.Fatal(err)
	}
	s, err := st.Claim(ctx, "yd-6", "g", b.Stage, "yard")
	if err != nil {
		t.Fatal(err)
	}
	yardEnv(t, st)["YARDR_SESSION"] = s.ID
	a.st = rejectTipUpdate{API: st}
	c := a.beadCmd()
	if out, err := run(t, c, "done", "yd-6"); err == nil || !strings.Contains(err.Error(), "cannot record the branch tip") {
		t.Fatalf("done with a rejected tip write: out %q, err %v", out, err)
	}
	got, err = st.GetBead(ctx, "yd-6")
	if err != nil || got.Stage != "new" || tip("yd-6") != nil {
		t.Fatalf("bead after a rejected tip write = %+v, tip %v, err %v; want new with no tip", got, tip("yd-6"), err)
	}
}

type rejectTipUpdate struct{ store.API }

func (s rejectTipUpdate) UpdateBead(ctx context.Context, id string, p store.BeadPatch, exp store.Expect, actor string) (*store.Bead, error) {
	if _, ok := p.Metadata["tip"]; ok {
		return nil, errors.New("tip write rejected")
	}
	return s.API.UpdateBead(ctx, id, p, exp, actor)
}
