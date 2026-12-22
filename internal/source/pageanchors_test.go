package source

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestPageAnchors(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", maxAnchorHeading+1)
	cases := []struct {
		name, kind, html string
		want             []PageAnchor
	}{
		{"a deck's slides", "deck",
			`<body><h1>Title</h1><section class="slide title" id="s1"><h2>One</h2><p>x</p><h3>not this</h3></section><section id=s2 class='slide'><h2>Two</h2></section></body>`,
			[]PageAnchor{{"s1", "One"}, {"s2", "Two"}}},
		{"a board's frames and not its lanes", "board",
			`<section class="lane" id="signup"><h2>Sign-up</h2><section class="frame phone" id="signup-a"><h3>A: one field</h3></section><aside class="frame note" id="why"><h3>Why</h3></aside></section>`,
			[]PageAnchor{{"signup-a", "A: one field"}, {"why", "Why"}}},
		{"a frame with no heading takes none from what follows", "board",
			`<section class="frame" id="a"><p>x</p></section><section class="lane"><h2>Next lane</h2><section class="frame" id="b"><section><p></p></section><h3>B</h3></section></section>`,
			[]PageAnchor{{"a", ""}, {"b", "B"}}},
		{"a frame in a frame gives both its heading", "board",
			`<div class="frame" id="out"><div class="frame" id="in"><h3>In</h3></div><h3>Out</h3></div>`,
			[]PageAnchor{{"out", "In"}, {"in", "In"}}},
		{"a kind's own class alone", "deck", `<section class="frame" id="a"></section><section class="slides" id="b"></section>`, nil},
		{"a document has none", "", `<section class="slide" id="a"></section>`, nil},
		{"no id, an empty one, one with a space and a second of the same", "deck",
			`<p class="slide"></p><p class="slide" id=""></p><p class="slide" id="a b"></p><p class="slide" id="c"><h2>First</h2></p><p class="slide" id="c"><h2>Second</h2></p>`,
			[]PageAnchor{{"c", "First"}}},
		{"an id of a hidden character or too long", "deck",
			"<p class=slide id='a\u202eb'></p><p class=slide id='\xff'></p><p class=slide id=" + strings.Repeat("i", maxAnchorID+1) + "></p>", nil},
		{"what is no markup", "deck",
			`<!-- <p class="slide" id="a"> --><!--><p class="slide" id="b"></p><script>"<p class='slide' id='c'>"</script><style></styles><p class=slide id=d></style><p title='<p class="slide" id="e">'></p>`,
			[]PageAnchor{{"b", ""}}},
		{"plaintext makes the rest text", "deck", `<p class="slide" id="a"></p><plaintext></plaintext><p class="slide" id="b"></p>`, []PageAnchor{{"a", ""}}},
		{"a heading of markup, entities and lines", "deck",
			"<SECTION CLASS=\"slide\" ID=\"a&amp;b\"><H2>B:\n  <em>two</em> <!-- not <b>this</b> -->steps<br>&amp; 1 < 2</H2></SECTION>",
			[]PageAnchor{{"a&b", "B: two steps & 1 < 2"}}},
		{"an empty heading, then one with words", "deck", `<div class="slide" id="a"><h2><img src="x"></h2><h3>Words</h3></div>`, []PageAnchor{{"a", "Words"}}},
		{"a heading nobody closed", "deck", `<div class="slide" id="a"><h2>Open<p></div><div class="slide" id="b"><h2>Last`, []PageAnchor{{"a", "Open"}, {"b", "Last"}}},
		{"a long heading and a turned one", "deck",
			"<div class=slide id=a><h2>" + long + "</h2></div><div class=slide id=b><h2>gnp\u202e.exe\a</h2></div>",
			[]PageAnchor{{"a", strings.Repeat("x", maxAnchorHeading-3) + "..."}, {"b", "gnp.exe"}}},
		{"an element with no content", "board", `<img class="frame" id="shot"><h3>Elsewhere</h3>`, []PageAnchor{{"shot", ""}}},
		{"a file that ends in a tag", "deck", `<p class="slide" id="a"></p><p class="slide" id="b"`, []PageAnchor{{"a", ""}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, over := PageAnchors([]byte(tc.html), tc.kind)
			if !reflect.DeepEqual(got, tc.want) || over != 0 {
				t.Errorf("PageAnchors = %+v, %d over, want %+v and none", got, over, tc.want)
			}
		})
	}
	board := func(n int) []byte {
		var b strings.Builder
		for i := 1; i <= n; i++ {
			fmt.Fprintf(&b, `<section class="frame" id="f%d"><h3>Frame %d</h3></section>`, i, i)
		}
		return []byte(b.String())
	}
	for n, want := range map[int]int{MaxPageAnchors: 0, 205: 205} {
		got, total := PageAnchors(board(n), "board")
		if len(got) != MaxPageAnchors || total != want || got[199] != (PageAnchor{"f200", "Frame 200"}) {
			t.Errorf("a board of %d frames lists %d, the last %+v, of %d, want 200 of %d", n, len(got), got[len(got)-1], total, want)
		}
	}
}
