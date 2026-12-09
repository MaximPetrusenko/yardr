package rpc

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/store"
)

// SourceStatus says, from the store, a row for each declared source in name
// order: whether a call of it can be made (set), cannot for want of its
// credential or of the command that mints it (missing), or is held back from
// the host its calls go to now (held), and how its service last answered, a
// check included. It makes no call and runs no command, and no list of it is
// null.
func TestSourceStatusSaysWhetherACallCanBeMade(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "yard.db"), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	ctx := context.Background()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	empty, err := sourceStatus(ctx, st)
	must(err)
	if raw, err := json.Marshal(empty); err != nil || string(raw) != `{"sources":[]}` {
		t.Errorf("a yard with no source answers %s, %v, want an empty array", raw, err)
	}

	// Nothing may reach the service or run the command that mints a token.
	var hits atomic.Int32
	service := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer service.Close()
	dir := t.TempDir()
	minted := filepath.Join(dir, "mint")
	scripttest.Write(t, minted, "#!/bin/sh\n: > "+filepath.Join(dir, "ran")+"\n")
	put := func(name, text string) {
		t.Helper()
		_, err := st.PutSource(ctx, name+".yaml", text, "jo")
		must(err)
	}
	env := func(name, content string) {
		t.Helper()
		file := filepath.Join(dir, name+".env")
		must(os.WriteFile(file, []byte(content), 0o600))
		_, err := st.SetSource(ctx, name, store.SourceEnvFile, file, "jo")
		must(err)
	}
	declared := func(name, base string) string {
		return fmt.Sprintf("name: %s\nbase: %s\ncredential: { env: %s_TOKEN, header: \"Authorization: Bearer {credential}\" }\ncheck: ping\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n",
			name, base, strings.ToUpper(name))
	}
	// Added out of order, to be read back by name.
	put("echo", "name: echo\nbase: "+service.URL+"\ncalls:\n  hello: { kind: read, request: { method: GET, path: /hello } }\n")
	put("delta", "name: delta\nbase: "+service.URL+"\ncredential: { env: DELTA_TOKEN, mint: [DELTA_APP_ID, DELTA_APP_KEY], header: \"Authorization: Bearer {credential}\" }\ncheck: ping\ncalls:\n  ping: { kind: read, request: { method: GET, path: /me } }\n")
	env("delta", "DELTA_APP_ID=app-1\nDELTA_APP_KEY=keys/app.pem\n")
	put("charlie", declared("charlie", service.URL))
	env("charlie", "CHARLIE_TOKEN=tok-not-to-be-seen\n")
	put("charlie", declared("charlie", "https://moved.example.com")) // its credential was given for the host above
	put("bravo", declared("bravo", service.URL))
	put("alpha", declared("alpha", service.URL))
	env("alpha", "ALPHA_TOKEN=tok-not-to-be-seen\n")
	must(st.SourceChecked(ctx, "alpha", "ping", 200, 30*time.Millisecond, "", "jo"))
	must(st.SourceChecked(ctx, "alpha", "ping", 401, 30*time.Millisecond, "", "jo"))

	board, err := sourceStatus(ctx, st)
	must(err)
	var seen []string
	rows := map[string]SourceStatusRow{}
	for _, row := range board.Sources {
		seen = append(seen, row.Source+" "+row.Credential)
		rows[row.Source] = row
	}
	if want := "alpha set, bravo missing, charlie held, delta missing, echo set"; strings.Join(seen, ", ") != want {
		t.Errorf("the rows are %q, want %q: a credential set, one never given, one given for another host, a mint with no command, and a source with no credential", strings.Join(seen, ", "), want)
	}
	if rows["echo"].Check != "" || rows["alpha"].Check != "ping" {
		t.Errorf("the check calls are %q and %q, want none for echo and ping for alpha", rows["echo"].Check, rows["alpha"].Check)
	}
	// The last answer is the latest, a check's among them, and a source nothing
	// answered has none: its row has no last at all.
	if last := rows["alpha"].Last; last == nil || last.Call != "ping" || last.Status != 401 || last.At.IsZero() || time.Since(last.At) > time.Minute {
		t.Errorf("alpha's last = %+v, want ping answered 401 just now", last)
	}
	raw, err := json.Marshal(rows["bravo"])
	must(err)
	if string(raw) != `{"source":"bravo","credential":"missing","check":"ping"}` {
		t.Errorf("a source nothing answered is %s", raw)
	}
	if raw, err = json.Marshal(rows["alpha"]); err != nil || !strings.Contains(string(raw), `"last":{"call":"ping","status":401,"at":"`) {
		t.Errorf("a source its service answered is %s, %v", raw, err)
	}

	// The command that mints delta's token is set: a call can be made.
	_, err = st.SetSource(ctx, "delta", store.SourceMintCommand, minted, "jo")
	must(err)
	board, err = sourceStatus(ctx, st)
	must(err)
	for _, row := range board.Sources {
		if row.Source == "delta" && row.Credential != "set" {
			t.Errorf("delta with its mint command is %s, want set", row.Credential)
		}
	}
	if hits.Load() != 0 {
		t.Errorf("SourceStatus sent %d requests", hits.Load())
	}
	if _, err := os.Stat(filepath.Join(dir, "ran")); !os.IsNotExist(err) {
		t.Errorf("SourceStatus ran the mint command (%v)", err)
	}
	if all, err := json.Marshal(board); err != nil || strings.Contains(string(all), "tok-not-to-be-seen") {
		t.Errorf("the board has a credential in it: %s, %v", all, err)
	}
	t.Run("unread source still has its last answer", func(t *testing.T) {
		last := map[string]store.Event{"later": {Data: map[string]any{"call": "ping", "status": float64(200)}}}
		row := sourceRow(store.Source{Name: "later", Text: "name: later\nbase: [not a base\n"}, last)
		if row.Credential != "unread" || row.Check != "" || row.Last == nil || row.Last.Call != "ping" || row.Last.Status != 200 {
			t.Errorf("row = %+v, want unread with no check and the last answer", row)
		}
	})
}
