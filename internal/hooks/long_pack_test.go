package hooks_test

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/source"
)

// Linux takes no argument of a command over 128 KiB. A thread of more than a
// page, a commit's checks and a long reply are all larger, so the packs'
// commands hand them to jq and curl on a stream. The stand-in answers each
// service's lists as 150 items on two pages, a page over the limit alone, most
// of it in a field no command passes on, as the yard takes no answer over
// source.MaxCommandOutput. It answers a post with the hash of the text that
// reached it as the id. The texts are of three-byte characters after a
// one-byte one, which jq before 1.8.2 breaks when it reads them raw.
func TestPackCommandsTakeMoreThanOneArgumentHolds(t *testing.T) {
	for _, tool := range []string{"curl", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed, and the packs' commands are written with it", tool)
		}
	}
	const posted = "<!-- yardr-reply k1 -->"
	hash := func(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }
	filler := strings.Repeat("a line of a comment. ", 80)
	// One item has the fields of every service's: each command picks its own.
	page := func(second bool) []map[string]any {
		from, to := 0, 100
		if second {
			from, to = 100, 150
		}
		var items []map[string]any
		for n := from; n < to; n++ {
			body := "a comment"
			if n == 149 {
				body += posted
			}
			items = append(items, map[string]any{"id": n, "body": body, "text": body, "blocks": filler, "createdAt": "2026-10-14T00:00:00Z",
				"ts": fmt.Sprintf("%d.000100", 1729156800+n), "name": "build", "context": "deploy",
				"status": "completed", "conclusion": "success", "state": "success"})
		}
		return items
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var sent struct {
			Body, Text, Query string
			Variables         struct {
				C     string
				Input struct{ Body string }
			}
		}
		_ = json.Unmarshal(raw, &sent)
		second := r.URL.Query().Get("page") == "2"
		var out any
		switch r.Method + " " + r.URL.Path {
		case "GET /repos/acme/web/issues/1/comments":
			out = page(second)
		case "POST /repos/acme/web/issues/1/comments":
			out = map[string]any{"id": hash(sent.Body)}
		case "POST /repos/acme/web/issues":
			out = map[string]any{"number": 7, "title": hash(sent.Body)}
		case "GET /repos/acme/web/pulls/1":
			out = map[string]any{"state": "open", "head": map[string]any{"sha": "abc"}, "base": map[string]any{"ref": "main"}}
		case "GET /repos/acme/web/commits/abc/check-runs":
			out = map[string]any{"check_runs": page(second)}
		case "GET /repos/acme/web/commits/abc/status":
			out = map[string]any{"statuses": page(second)}
		case "POST /conversations.replies":
			second = strings.Contains(string(raw), "cursor=next")
			out = map[string]any{"ok": true, "messages": page(second), "has_more": !second,
				"response_metadata": map[string]any{"next_cursor": "next"}}
		case "POST /chat.postMessage":
			out = map[string]any{"ok": true, "ts": hash(sent.Text)}
		case "POST /graphql":
			second = sent.Variables.C == "next"
			out = map[string]any{"data": map[string]any{"issue": map[string]any{"comments": map[string]any{
				"nodes": page(second), "pageInfo": map[string]any{"hasNextPage": !second, "endCursor": "next"}}}}}
			if strings.Contains(sent.Query, "commentCreate") {
				out = map[string]any{"data": map[string]any{"commentCreate": map[string]any{"success": true,
					"comment": map[string]any{"id": hash(sent.Variables.Input.Body)}}}}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			out = map[string]any{"message": "Not Found"}
		}
		_ = json.NewEncoder(w).Encode(out)
	}))
	defer srv.Close()
	long := "a" + strings.Repeat("字", 60000)
	type in = map[string]any
	for _, tc := range []struct {
		command, verb string
		in            in
		items         int    // how many messages or checks it answers
		id            string // the id it answers, or the title of what it opened
	}{
		{"github/github/thread", "read", in{"thread": "acme/web#1"}, 150, ""},
		{"github/github/thread", "posted", in{"thread": "acme/web#1", "key": "k1"}, 0, "149"},
		{"github/github/thread", "reply", in{"thread": "acme/web#1", "key": "k1", "body": long + "\n"}, 0, hash(long + "\n\n" + posted)},
		{"github/github/thread", "open", in{"in": "acme/web", "title": "t", "key": "k1", "body": long + " \n"}, 0, hash(long + "\n\n<!-- yardr-thread k1 -->")},
		{"github/github/ci", "", in{"repo": "acme/web", "number": 1, "sha": "abc"}, 300, ""},
		{"slack/slack/thread", "read", in{"thread": "C1:1729156800.000100"}, 150, ""},
		{"slack/slack/thread", "reply", in{"thread": "C1:1729156800.000100", "body": long + "\n"}, 0, hash(long)},
		{"linear/linear/thread", "read", in{"thread": "YRD-1"}, 150, ""},
		{"linear/linear/thread", "reply", in{"thread": "YRD-1", "key": "k1", "parent": "", "body": long}, 0, hash(long)},
	} {
		t.Run(tc.command+" "+tc.verb, func(t *testing.T) {
			env := append(os.Environ(), "YARDR_SOURCE_BASE="+srv.URL,
				"GITHUB_TOKEN=tok", "SLACK_BOT_TOKEN=tok", "LINEAR_API_KEY=tok")
			var out struct {
				ID, Title        string
				Messages, Checks []any
			}
			err := source.Run(t.Context(), tc.command, []string{"bash", "../../packs/" + tc.command, tc.verb}, tc.in, env, "", 0,
				func(raw []byte) error { return json.Unmarshal(raw, &out) })
			if err != nil {
				t.Fatal(err)
			}
			if tc.verb == "open" {
				out.ID = out.Title
			}
			if n := len(out.Messages) + len(out.Checks); n != tc.items || out.ID != tc.id {
				t.Fatalf("answered %d items and id %q, want %d and %q", n, out.ID, tc.items, tc.id)
			}
		})
	}
}
