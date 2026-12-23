package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"yardr.dev/yardr/contrib/github-standin"
	"yardr.dev/yardr/contrib/linear-standin"
	"yardr.dev/yardr/internal/edgelink"
	"yardr.dev/yardr/internal/standin"
	"yardr.dev/yardr/internal/store"
)

// serveWith is the handler over throwaway stand-ins, with the edge or none
// (nil), on a server of its own.
func serveWith(t *testing.T, edge *standin.Edge) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(handler(&githubstandin.Server{}, &linearstandin.Server{Key: "lin-test"}, &standin.Server{CRMToken: "crm-standin"}, edge))
	t.Cleanup(srv.Close)
	return srv
}

// With -edge the stand-in edge answers at its own paths, on the address the
// other stand-ins answer at, which answer as they did. Without it nothing
// answers there: a path of the edge is not found.
func TestEdgeBesideTheOtherStandIns(t *testing.T) {
	edge, err := standInEdge()
	if err != nil {
		t.Fatal(err)
	}
	with, without := serveWith(t, edge), serveWith(t, nil)
	status := func(srv *httptest.Server, method, path string) int {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Authorization", "Bearer crm-standin")
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	for _, c := range []struct {
		method, path          string
		withEdge, withoutEdge int
	}{
		{"GET", "/edge/key", http.StatusOK, http.StatusNotFound},
		// What a yard signs the edge's other calls with: the edge is reached,
		// and refuses what is not signed.
		{"GET", "/edge/link", http.StatusUnauthorized, http.StatusNotFound},
		{"POST", "/edge/enrol", http.StatusUnauthorized, http.StatusNotFound},
		{"POST", "/mint/google", http.StatusUnauthorized, http.StatusNotFound},
		{"POST", "/member/add", http.StatusUnauthorized, http.StatusNotFound},
		{"POST", "/preview/report", http.StatusUnauthorized, http.StatusNotFound},
		{"GET", "/crm/me", http.StatusOK, http.StatusOK},
	} {
		if got := status(with, c.method, c.path); got != c.withEdge {
			t.Errorf("with an edge, %s %s = %d, want %d", c.method, c.path, got, c.withEdge)
		}
		if got := status(without, c.method, c.path); got != c.withoutEdge {
			t.Errorf("with no edge, %s %s = %d, want %d", c.method, c.path, got, c.withoutEdge)
		}
	}
}

// A yard connects to the edge of -edge with no code, as the yard kestrel of
// the account ada, and its report of a kept page is answered with the host an
// edge gives a preview: what a page of the view draws as the page's address.
// The yard's own client makes the calls, signed as it signs them, so what the
// handler mounts leaves the signatures as they were. A yard that enrols
// findable is looked up at its address.
func TestEdgeApprovesAYardAtOnce(t *testing.T) {
	edge, err := standInEdge()
	if err != nil {
		t.Fatal(err)
	}
	srv := serveWith(t, edge)
	ctx := context.Background()
	client := &edgelink.Client{URL: srv.URL, HTTP: srv.Client()}
	key, err := client.Key(ctx)
	if err != nil || key != edge.PublicKey() {
		t.Fatalf("the edge's key = %q, %v; want %q", key, err, edge.PublicKey())
	}
	_, yard, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	en, err := client.Enrol(ctx, key, yard, "enc", "demo", true)
	if err != nil {
		t.Fatal(err)
	}
	if en.Code != "" || en.Handle != "ada" || en.Name != "kestrel" || en.Email != "ada@example.com" {
		t.Fatalf("the enrolment holds code %q, handle %q, name %q and email %q; want ada's yard kestrel, approved with no code",
			en.Code, en.Handle, en.Name, en.Email)
	}
	got, err := client.PreviewReport(ctx, key, yard, edgelink.PreviewReport{App: "page-1", Kind: store.PreviewKindPage, State: "running"})
	if want := "p-1." + standin.PreviewBaseDefault; err != nil || got.Host != want {
		t.Fatalf("the report of a kept page was answered %+v, %v; want the host %s", got, err, want)
	}
	resp, err := srv.Client().Get(srv.URL + "/.well-known/webfinger?resource=" + url.QueryEscape(srv.URL+"/ada/kestrel"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("the lookup of a findable yard = %d, want 200", resp.StatusCode)
	}
}
