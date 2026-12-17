package main

import (
	"io"
	"log"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// The other turns need to work even where there is no Copilot to drive.
// A recorder and a virtual clock let THINK stream its whole answer here.
func TestTurns(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		p := &provider{tools: 1, nap: 3, text: time.Second, log: log.New(io.Discard, "", 0), retries: make(map[string]int)}
		for _, tc := range []struct {
			msgs   string
			status int
			want   string
		}{
			{`{"role":"user","content":"RETRY"}`, 503, "try again"},
			{`{"role":"user","content":"RETRY"}`, 503, "try again"},
			{`{"role":"user","content":"RETRY"}`, 200, "All done."},
			{`{"role":"user","content":"THINK"}`, 200, "reasoning_content"},
			{`{"role":"user","content":"ASK"}`, 200, "Which colour"},
			{`{"role":"tool"},{"role":"user","content":[{"text":"LO"},{"text":"NG"}]}`, 200, "sleep 3"},
			{`{"role":"user","content":"LONG"},{"role":"tool"}`, 200, "All done."},
		} {
			body := `{"stream":true,"tools":[{"function":{"name":"other","parameters":{"properties":{"args":{"type":["string","null"]}}}}},{"function":{"name":"bash"}},{"function":{"name":"ask_user"}}],"messages":[` + tc.msgs + `]}`
			w := httptest.NewRecorder()
			p.ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(body)))
			if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) || (tc.status == 200 && !strings.HasSuffix(w.Body.String(), "data: [DONE]\n\n")) {
				t.Fatalf("%s: want %d with %q, got %d %s", tc.msgs, tc.status, tc.want, w.Code, w.Body)
			}
		}
	})
}
