package server

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/config"
	"yardr.dev/yardr/internal/scripttest"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/internal/store"
)

// signing is a source that signs a delivery's body as GitHub does, with a
// normalize that answers one envelope whatever it is given.
const signing = `name: acme
hook:
  verify:
    scheme: hmac-sha256
    signed: body
    signature: { header: Acme-Signature, encoding: hex, prefix: "sha256=" }
    delivery: { header: Acme-Delivery }
  bodies: unique
  normalize: [normalize]
`

const signingNormalize = `#!/bin/sh
cat >/dev/null
printf '%s' '{"type":"ping","action":"create","text":"hi","actor":{"id":"u1","name":"Ann"}}'
`

// signedHook gives the yard in c, while no server runs on it, the hook acme
// of the source signing, and returns one delivery of it.
func signedHook(t *testing.T, c *config.Config) (http.Header, []byte) {
	t.Helper()
	const key = "test_secret"
	secret := filepath.Join(c.Home, "acme.secret")
	if err := os.WriteFile(secret, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	decl := t.TempDir()
	if err := os.WriteFile(filepath.Join(decl, "normalize"), []byte(signingNormalize), 0o755); err != nil {
		t.Fatal(err)
	}
	d, err := source.Parse("acme.yaml", []byte(signing))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CopyCommandFiles(decl, c.Home); err != nil {
		t.Fatal(err)
	}
	scripttest.Relink(t, filepath.Join(c.Home, "sources", d.Name))
	st, err := store.Open(c.DBPath(), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	if _, err := st.PutSource(context.Background(), "acme.yaml", signing, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.PutHook(context.Background(), store.Hook{Name: "acme", Source: "acme", SecretFile: secret}, "me"); err != nil {
		t.Fatal(err)
	}
	body := []byte(`{"said":"` + strings.Repeat("a delivery of two halves ", 20) + `"}`)
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write(body)
	return http.Header{
		"Acme-Signature": {"sha256=" + hex.EncodeToString(mac.Sum(nil))},
		"Acme-Delivery":  {"d1"},
	}, body
}

// dialHooks is a connection to the listener at addr and what reads its
// answers.
func dialHooks(t *testing.T, addr string) (net.Conn, *bufio.Reader) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	// A fuse: no read or write of a test that passes comes near it.
	if err := conn.SetDeadline(time.Now().Add(30 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn, bufio.NewReader(conn)
}

// answerOf reads one answer: its status and body, or status 0 and why there
// is none.
func answerOf(r *bufio.Reader) (int, string) {
	resp, err := http.ReadResponse(r, nil)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return 0, err.Error()
	}
	return resp.StatusCode, strings.TrimSpace(string(body))
}

// halfDelivery sends a delivery of hook acme to addr up to the middle of its
// body, and returns the connection, what reads its answer and the rest of the
// body. It asks to be told when the body is read (Expect: 100-continue),
// which the server does once the handler reads it: by the time this returns,
// the delivery is in hand.
func halfDelivery(t *testing.T, addr string, header http.Header, body []byte) (net.Conn, *bufio.Reader, []byte) {
	t.Helper()
	conn, answers := dialHooks(t, addr)
	var head strings.Builder
	fmt.Fprintf(&head, "POST /hooks/acme HTTP/1.1\r\nHost: %s\r\nContent-Length: %d\r\nExpect: 100-continue\r\n", addr, len(body))
	if err := header.Write(&head); err != nil {
		t.Fatal(err)
	}
	head.WriteString("\r\n")
	if _, err := io.WriteString(conn, head.String()); err != nil {
		t.Fatal(err)
	}
	if code, why := answerOf(answers); code != http.StatusContinue {
		t.Fatalf("asked for the body with %d %s, want 100", code, why)
	}
	if _, err := conn.Write(body[:len(body)/2]); err != nil {
		t.Fatal(err)
	}
	return conn, answers, body[len(body)/2:]
}

// hookEvents counts the deliveries the yard in c recorded, once no server
// holds its store.
func hookEvents(t *testing.T, c *config.Config) int {
	t.Helper()
	st, err := store.Open(c.DBPath(), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(context.Background())
	events, err := st.Events(context.Background(), "", 100)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, e := range events {
		if e.Kind == "hook" {
			n++
		}
	}
	return n
}

func waitStopped(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("server did not stop")
	}
}

// A delivery the listener has begun to serve when the server stops, as at a
// replace, is answered and recorded. One that comes meanwhile on a connection
// kept alive is turned away.
func TestStopAnswersADeliveryInHand(t *testing.T) {
	c := home(t)
	header, body := signedHook(t, c)
	// A bound no passing run reaches, so that a slow machine cannot end the
	// wait while the rest of the body is on its way.
	addr, done, stop := startStoppableOnFreeAddr(t, &runner{c: c, hookGrace: time.Minute}, func(addr string) { c.HookAddr = addr })

	const stray = "POST /hooks/none HTTP/1.1\r\nHost: yard\r\nContent-Length: 0\r\n\r\n"
	kept, keptAnswers := dialHooks(t, addr)
	io.WriteString(kept, stray)
	if code, why := answerOf(keptAnswers); code != http.StatusNotFound {
		t.Fatalf("a delivery to no hook = %d %s, want 404", code, why)
	}
	conn, answers, rest := halfDelivery(t, addr, header, body)

	stop()
	waitFor(t, "the listener to take no more connections", func() bool { return !listens(addr) })
	io.WriteString(kept, stray)
	if code, why := answerOf(keptAnswers); code != http.StatusServiceUnavailable {
		t.Errorf("a delivery on a kept connection during the stop = %d %s, want 503", code, why)
	}

	if _, err := conn.Write(rest); err != nil {
		t.Errorf("the rest of the body: %v", err)
	}
	if code, why := answerOf(answers); code != http.StatusOK || !strings.Contains(why, `"seq"`) {
		t.Errorf("the delivery in hand = %d %s, want 200 and its seq", code, why)
	}
	waitStopped(t, done)
	if n := hookEvents(t, c); n != 1 {
		t.Errorf("%d deliveries recorded, want 1", n)
	}
}

// A body that never ends holds the stop for the bound and no longer: its
// connection is then cut.
func TestStopGivesUpOnADeliveryAtTheBound(t *testing.T) {
	c := home(t)
	header, body := signedHook(t, c)
	logged := &lockedBuffer{}
	const bound = 200 * time.Millisecond
	addr, done, stop := startStoppableOnFreeAddr(t, &runner{c: c, hookGrace: bound, log: slog.New(slog.NewTextHandler(logged, nil))},
		func(addr string) { c.HookAddr = addr })
	_, answers, _ := halfDelivery(t, addr, header, body)

	began := time.Now()
	stop()
	// A second of slack keeps a loaded scheduler from making this timer flaky.
	maxWait := bound + time.Second
	var waited time.Duration
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
		waited = time.Since(began)
	case <-time.After(maxWait):
		t.Fatalf("server did not stop within %v (delivery bound %v)", maxWait, bound)
	}
	if waited < bound {
		t.Errorf("the server stopped after %v, without waiting %v for the delivery", waited, bound)
	}
	if waited > maxWait {
		t.Errorf("the server stopped after %v, past its %v bound plus scheduling margin", waited, bound)
	}
	// The line is what says the bound ended the wait: the listener's own read
	// timeout would end it too, far later.
	if !strings.Contains(logged.String(), "deliveries still in hand") {
		t.Errorf("no warning that the bound ran out:\n%s", logged.String())
	}
	// Closing the listener ahead of the server is the stop's own doing, not
	// the receiver failing.
	if strings.Contains(logged.String(), "hook receiver stopped") {
		t.Errorf("the stop is logged as an error:\n%s", logged.String())
	}
	// The connection is cut, or carries a refusal of the half body.
	if code, why := answerOf(answers); code == http.StatusOK {
		t.Errorf("half a delivery = %d %s", code, why)
	}
}

// operatorsDevice makes jo the operator of c's yard, before its server starts,
// and answers the token of a device of theirs.
func operatorsDevice(t *testing.T, c *config.Config) string {
	t.Helper()
	ctx := context.Background()
	st, err := store.Open(c.DBPath(), agents.Catalogue())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(ctx)
	if _, err := st.AddUser(ctx, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	if err := st.SetSetting(ctx, store.OperatorSetting, "jo", "jo"); err != nil {
		t.Fatal(err)
	}
	d, err := st.AddDevice(ctx, "jo", "phone", "jo")
	if err != nil {
		t.Fatal(err)
	}
	return d.Token
}

// A device's event stream never ends by itself, so the stop cuts it and does
// not wait out the bound for it.
func TestStopDoesNotWaitForADeviceStream(t *testing.T) {
	c := home(t)
	token := operatorsDevice(t, c)
	addr, done, stop := startStoppableOnFreeAddr(t, &runner{c: c, hookGrace: time.Hour}, func(addr string) { c.HookAddr = addr })
	conn, answers := dialHooks(t, addr)
	fmt.Fprintf(conn, "GET /user/events HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n\r\n", addr, token)
	resp, err := http.ReadResponse(answers, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the stream = %d, want 200", resp.StatusCode)
	}

	stop()
	waitStopped(t, done)
	// It was cut, and did not end by itself.
	if _, err := io.ReadAll(resp.Body); err == nil {
		t.Error("the stream ended whole: the stop did not cut it")
	}
}

// The count of a delivery ends when the listener is done with its answer, not
// when the handler returns, and a request that came down the edge link, which
// the same handler serves, is neither counted nor turned away.
func TestDeliveryCountOutlivesItsHandler(t *testing.T) {
	d := &deliveries{grace: 50 * time.Millisecond}
	handler := d.count(http.NotFoundHandler())
	conn, peer := net.Pipe()
	defer conn.Close()
	defer peer.Close()
	serve := func(req *http.Request) int {
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec.Code
	}
	onListener := func() *http.Request {
		req := httptest.NewRequest(http.MethodPost, "/hooks/none", nil)
		return req.WithContext(d.connContext(req.Context(), conn))
	}
	if code := serve(onListener()); code != http.StatusNotFound {
		t.Fatalf("a delivery = %d, want the handler's 404", code)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	if d.settle(ln) {
		t.Fatal("the count ended with the handler's return, before the answer is written")
	}
	if code := serve(onListener()); code != http.StatusServiceUnavailable {
		t.Errorf("a late delivery on the listener = %d, want 503", code)
	}
	if code := serve(httptest.NewRequest(http.MethodPost, "/hooks/none", nil)); code != http.StatusNotFound {
		t.Errorf("a delivery down the edge link during the stop = %d, want the handler's 404", code)
	}
	d.connState(conn, http.StateIdle)
	if !d.settle(ln) {
		t.Error("the count did not end when the connection went idle")
	}
}
