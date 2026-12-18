package mcp_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"yardr.dev/yardr/internal/mcp"
	"yardr.dev/yardr/internal/store"
)

// Put the change exactly between reading the work and opening the
// subscription. It must arrive from the retained log, even after a move on.
type beforeStream struct {
	mcp.Yard
	run func()
}

func (b beforeStream) Subscribe(ctx context.Context, after uint64) (<-chan store.Event, error) {
	b.run()
	return b.Yard.Subscribe(ctx, after)
}

func waitClient(t *testing.T, s *mcp.Service) func(string, map[string]any, bool) map[string]any {
	t.Helper()
	client := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "wait-test", Version: "1"}, nil)
	cs := connect(t, s, client)
	return func(name string, args map[string]any, wantError bool) map[string]any {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		res, err := cs.CallTool(ctx, &sdkmcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		if res.IsError != wantError {
			t.Fatalf("%s(%v): error %v, %s", name, args, res.IsError, toolText(t, res))
		}
		out, _ := res.StructuredContent.(map[string]any)
		return out
	}
}

func TestWaitUntilStage(t *testing.T) {
	y := newYard(t)
	y.depot(t, "mill")
	line, err := store.ParseFlow("backlog -> new\nnew -> merged on done | backlog\nmerged terminal\n")
	if err != nil {
		t.Fatal(err)
	}
	line.Name = "line"
	if _, err := y.st.PutFlow(y.ctx, *line, "ada"); err != nil {
		t.Fatal(err)
	}
	if err := y.st.SetFlowPointer(y.ctx, "mill", "", "line", "ada"); err != nil {
		t.Fatal(err)
	}
	id := y.bead(t, store.NewBead{Title: "Print", Depot: "mill", Stage: "backlog", For: "ada"})
	other := y.work(t, "Other", "mill", "bob")
	moves := make(chan error, 1)
	st := beforeStream{Yard: y.st, run: func() {
		for _, stage := range []string{"new", "merged"} {
			if _, err := y.st.Advance(y.ctx, id, stage, store.Expect{}, "ada"); err != nil {
				moves <- err
				return
			}
		}
		moves <- nil
	}}
	call := waitClient(t, &mcp.Service{Yard: st, User: "ada"})
	call(mcp.ToolWaitUntil, map[string]any{"work": other, "stage": "backlog"}, true)
	for _, stage := range []string{"backlog", "new"} {
		got := call(mcp.ToolWaitUntil, map[string]any{"work": id, "stage": stage}, false)
		if got["reason"] != "condition_met" || got["work"] != id {
			t.Fatalf("wait for %s: %v", stage, got)
		}
		if stage == "new" && got["stage"] != "merged" {
			t.Fatalf("stale stage: %v", got)
		}
	}
	if err := <-moves; err != nil {
		t.Fatal(err)
	}
	got := call(mcp.ToolWaitUntil, map[string]any{"work": id, "stage": "unused"}, false)
	if got["reason"] != "closed" {
		t.Fatalf("closed: %v", got)
	}
}

func TestWaitUntilMailReplay(t *testing.T) {
	y := newYard(t)
	send := func(to, text, from string) {
		if err := y.st.Mail(y.ctx, to, text, from); err != nil {
			t.Fatal(err)
		}
	}
	send("ada", "old", "yardmaster")
	call := waitClient(t, &mcp.Service{Yard: y.st, User: "ada", Wait: time.Millisecond})
	sent := call(mcp.ToolAskTheYardmaster, map[string]any{"message": "When?", "wait": false}, false)
	args := map[string]any{"mail_from": sent["mail_from"], "after": sent["after"]}
	got := call(mcp.ToolWaitUntil, args, false)
	if got["reason"] != "timeout" || got["after"] != sent["after"] {
		t.Fatalf("timeout: %v", got)
	}
	send("bob", "private", "yardmaster")
	send("ada", "different sender", "bob")
	send("ada", "soon", "yardmaster")
	seq, err := y.st.Head(y.ctx)
	if err != nil {
		t.Fatal(err)
	}
	args["timeout_seconds"] = 1800
	got = call(mcp.ToolWaitUntil, args, false)
	if got["reason"] != "condition_met" || fmt.Sprint(got["mail"]) != fmt.Sprint(seq) || got["after"] != got["mail"] {
		t.Fatalf("reply: %v, want %d", got, seq)
	}
	if box, err := y.st.UserInbox(y.ctx, "ada", 0, "ada"); err != nil || box.Unread != 3 {
		t.Fatalf("inbox: %v, %v", box, err)
	}
	for _, bad := range []map[string]any{
		{}, {"stage": "new"}, {"work": "sample", "stage": "new", "mail_from": "bob"},
		{"mail_from": "bob", "after": -1}, {"mail_from": "bob", "timeout_seconds": 0},
		{"mail_from": "bob", "timeout_seconds": 1801}, {"mail_from": "bob", "timeout_seconds": 1.5},
	} {
		call(mcp.ToolWaitUntil, bad, true)
	}
}

// The progress heartbeat can run as often as it likes. Once the question
// is sent, no inbox read is needed to notice the reply.
type streamOnlyYard struct {
	mcp.Yard
	reads int
}

func (s *streamOnlyYard) UserInbox(ctx context.Context, user string, limit int, actor string) (*store.Mailbox, error) {
	s.reads++
	return s.Yard.UserInbox(ctx, user, limit, actor)
}

func TestAskWaitDoesNotPoll(t *testing.T) {
	y := newYard(t)
	st := &streamOnlyYard{Yard: y.st}
	service := &mcp.Service{Yard: st, User: "ada", Wait: 5 * time.Second, ProgressInterval: time.Millisecond}
	beats := 0
	result, err := service.AskTheYardmaster(y.ctx, "Ready?", true, func(string) {
		beats++
		if beats == 3 {
			if err := y.st.Mail(y.ctx, "ada", "Ready.", "yardmaster"); err != nil {
				t.Fatal(err)
			}
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if st.reads != 0 || result.Structured["reply"] != "Ready." {
		t.Fatalf("read inbox %d times, result %v", st.reads, result)
	}
}
