package store

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// askAll asks s as the peer name does until nothing waits, each time after
// the last message it was handed, and returns the pages.
func askAll(t *testing.T, s *Store, name, key string) (pages [][]PeerMessage) {
	t.Helper()
	after := uint64(0)
	for {
		page, err := s.PeerHandOver(context.Background(), name, key, after, nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Messages) == 0 {
			return pages
		}
		pages = append(pages, page.Messages)
		after = page.Messages[len(page.Messages)-1].Seq
	}
}

// A peer that asks says what it has by one number, the last it took, so a
// page may hold no message past one it left out: the next question would
// end that one as sent. Mail with files larger together than a page crosses
// whole, its files first.
func TestPeerHandOverMailWithLargeFiles(t *testing.T) {
	t.Parallel()
	a, b, _ := mailLinked(t)
	ctx := context.Background()
	if _, err := a.AllowPeer(ctx, "b", PeerAllow{Send: []string{PeerFile}}, "jo"); err != nil {
		t.Fatal(err)
	}
	if err := a.PeerHeard(ctx, "b", b.key, Says("")); err != nil {
		t.Fatal(err)
	}
	var files []BlobFile
	for _, text := range []string{"a", "b"} {
		ref, err := a.PutBlob(ctx, []byte(strings.Repeat(text, 700<<10)))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, BlobFile{Hash: ref.Hash, Name: text + ".txt"})
	}
	if _, err := a.MailPeer(ctx, "jo", "b", "both drawings", "jo", files...); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, page := range askAll(t, a.Store, "b", b.key) {
		for _, m := range page {
			kinds = append(kinds, m.Kind)
		}
	}
	if !slices.Equal(kinds, []string{PeerFile, PeerFile, PeerMail}) {
		t.Fatalf("the peer was handed %v", kinds)
	}
}

// A page ends at the first message that does not fit it, by bytes or by
// count, and the next begins with that one. A message larger than a page
// goes alone. One that is handed to nobody takes no room and ends no page:
// one given up before, or of a kind the link stopped carrying.
func TestPeerHandOverPages(t *testing.T) {
	t.Parallel()
	const failed, dropped = -1, -2 // a message of 600 KB that is handed to nobody
	for name, c := range map[string]struct {
		queued []int // the size of each message's body, in KB
		want   []int // how many messages each page holds
	}{
		"all fit":                    {[]int{300, 300, 300}, []int{3}},
		"exactly full":               {[]int{512, 512, 1}, []int{2, 1}},
		"small ones behind a large":  {[]int{600, 600, 1, 1}, []int{1, 3}},
		"larger than a page, first":  {[]int{1500, 1, 1}, []int{1, 2}},
		"larger than a page, behind": {[]int{1, 1500, 1}, []int{1, 1, 1}},
		"more than a page's count":   {slices.Repeat([]int{1}, pullBatch+1), []int{pullBatch, 1}},
		"given up ones between":      {[]int{1, failed, failed, 1}, []int{2}},
		"dropped ones between":       {[]int{1, dropped, dropped, 1}, []int{2}},
		"handed to nobody, full":     {[]int{600, failed, 600, dropped, 1}, []int{1, 2}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, err := openStore(t, filepath.Join(t.TempDir(), "y.db"))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close(context.Background())
			ctx := context.Background()
			key := Public(newKey(t))
			if _, err := s.AddPeer(ctx, Peer{Name: "north", Key: key}, "jo"); err != nil {
				t.Fatal(err)
			}
			p, err := s.AllowPeer(ctx, "north", PeerAllow{Send: []string{PeerFile, PeerPing}}, "jo")
			if err != nil {
				t.Fatal(err)
			}
			var want, got []uint64
			for _, kb := range c.queued {
				kind, size := PeerFile, kb
				if kb < 0 {
					kind, size = PeerPing, 600
				}
				var m *PeerOut
				if err := s.write(func(w *wtx) (err error) {
					m, err = w.queuePeer(p, PeerMessage{ID: newPeerMessageID(), Kind: kind, Body: json.RawMessage(`"` + strings.Repeat("x", size<<10-2) + `"`)}, "jo")
					return err
				}); err != nil {
					t.Fatal(err)
				}
				if kb == failed {
					if err := s.PeerRefused(ctx, "north", m.Seq, "refused"); err != nil {
						t.Fatal(err)
					}
				} else if kb != dropped {
					want = append(want, m.Seq)
				}
			}
			if _, err := s.AllowPeer(ctx, "north", PeerAllow{NoSend: []string{PeerPing}}, "jo"); err != nil {
				t.Fatal(err)
			}
			var sizes []int
			for _, page := range askAll(t, s, "north", key) {
				sizes = append(sizes, len(page))
				for _, m := range page {
					got = append(got, m.Seq)
				}
			}
			if !slices.Equal(got, want) || !slices.Equal(sizes, c.want) {
				t.Fatalf("handed over %v in pages of %v, want %v in pages of %v", got, sizes, want, c.want)
			}
		})
	}
}
