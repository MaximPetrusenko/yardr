package packs_test

import (
	"html"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/source"
	"yardr.dev/yardr/packs"
)

// maxPageFrame is what a default frame may weigh, the page's, the deck's and
// the board's alike. It is copied into every page made in it, so what it
// weighs, it weighs once for each page.
const maxPageFrame = 16 << 10

// defaultKinds are the kinds of page the default line carries a frame for.
var defaultKinds = []string{pack.FrameKindPage, pack.FrameKindDeck, pack.FrameKindBoard}

// defaultFrame is the default frame for a kind of page as the binary carries
// it.
func defaultFrame(t *testing.T, kind string) string {
	t.Helper()
	b, err := fs.ReadFile(packs.FS, packs.PageFrame+"/frames/"+kind+".html")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pageFrame is the default page frame as the binary carries it.
func pageFrame(t *testing.T) string { return defaultFrame(t, pack.FrameKindPage) }

// frameElement is what stands in the frame's one element of that tag, which
// has no attributes.
func frameElement(t *testing.T, frame, tag string) string {
	t.Helper()
	m := regexp.MustCompile(`(?s)<` + tag + `>(.*?)</` + tag + `>`).FindStringSubmatch(frame)
	if m == nil {
		t.Fatalf("the frame has no <%s> element", tag)
	}
	return m[1]
}

// frameComment is the comment that opens the frame: the contract its authors
// write against, which a page's author is shown.
func frameComment(t *testing.T, frame string) string {
	t.Helper()
	if !strings.HasPrefix(frame, "<!-- ") {
		t.Fatalf("the frame does not open with a comment of its own: %.40q", frame)
	}
	end := strings.Index(frame, "-->")
	if end < 0 {
		t.Fatal("the frame's opening comment does not end")
	}
	return frame[len("<!--"):end]
}

type cssRule struct{ selector, body string }

// cssRules are the rules of a stylesheet that hold declarations, those inside
// an @media block as rules of their own, with the selector as written.
func cssRules(css string) []cssRule {
	// A comment before a rule would else be read as part of its selector.
	css = regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	var rules []cssRule
	for _, m := range regexp.MustCompile(`([^{}]+)\{([^{}]*)\}`).FindAllStringSubmatch(css, -1) {
		rules = append(rules, cssRule{strings.TrimSpace(m[1]), m[2]})
	}
	return rules
}

// declarations are the name and value pairs of a rule's body, without the
// spaces after a colon.
func declarations(body string) map[string]string {
	out := map[string]string{}
	for _, d := range strings.Split(body, ";") {
		name, value, ok := strings.Cut(d, ":")
		if ok {
			out[strings.TrimSpace(name)] = strings.TrimSpace(value)
		}
	}
	return out
}

// ruleFor is what the stylesheet's rules of exactly that selector declare,
// and fails where it has none.
func ruleFor(t *testing.T, css, selector string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, r := range cssRules(css) {
		if r.selector == selector {
			for name, value := range declarations(r.body) {
				out[name] = value
			}
		}
	}
	if len(out) == 0 {
		t.Fatalf("no rule for %s in %.60q", selector, css)
	}
	return out
}

// rootTokens are the declarations of the stylesheet's two :root rules, the
// dark tokens first and the light theme's after them.
func rootTokens(t *testing.T, css string) (dark, light map[string]string) {
	t.Helper()
	var roots []map[string]string
	for _, r := range cssRules(css) {
		if r.selector == ":root" {
			roots = append(roots, declarations(r.body))
		}
	}
	if len(roots) != 2 {
		t.Fatalf("%d :root rules, want the dark tokens and the light theme's", len(roots))
	}
	return roots[0], roots[1]
}

// dress puts a title and a fragment in a frame by the three substitutions the
// frame's contract names, which is as much of a page's making as these tests
// need: the title in the title element and where its marker stands, and the
// fragment where its marker stands.
func dress(frame, fragment, title string) string {
	esc := html.EscapeString(title)
	i, j := strings.Index(frame, "<title>"), strings.Index(frame, "</title>")
	s := frame[:i+len("<title>")] + esc + frame[j:]
	s = strings.Replace(s, "<!--yardr:title-->", esc, 1)
	return strings.Replace(s, "<!--yardr:content-->", fragment, 1)
}

// The default line is a pack of frames alone, read as any pack is: a frame for
// a page, one for a deck and one for a board, each meeting what the pack check
// holds a frame of its kind to, and each weighing what its budget allows.
func TestPageFrameIsAFrameAlone(t *testing.T) {
	sub, err := fs.Sub(packs.FS, packs.PageFrame)
	if err != nil {
		t.Fatal(err)
	}
	p, err := pack.Load(sub, packs.Embedded)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != packs.PageFrame || p.API != 18 || p.Kind != "" {
		t.Errorf("pack %q, API %d, kind %q: want pageframe, API 18, of no kind", p.Name, p.API, p.Kind)
	}
	for kind, got := range map[string]*pack.FrameFile{pack.FrameKindPage: p.Frame, pack.FrameKindDeck: p.Frames[pack.FrameKindDeck], pack.FrameKindBoard: p.Frames[pack.FrameKindBoard]} {
		frame := defaultFrame(t, kind)
		if got == nil || got.File != "frames/"+kind+".html" || got.Bytes != len(frame) {
			t.Errorf("%s frame %+v: want frames/%s.html, %d bytes", kind, got, kind, len(frame))
		}
		if len(frame) > maxPageFrame {
			t.Errorf("the %s frame is %d bytes, over its budget of %d: every page made in it carries them", kind, len(frame), maxPageFrame)
		}
		if problems := pack.FrameProblems([]byte(frame), kind); len(problems) > 0 {
			t.Errorf("the %s frame does not meet what a frame of its kind is held to: %v", kind, problems)
		}
	}
	if len(p.Frames) != 2 {
		t.Errorf("the pack carries a frame for %d kinds beside the page's, want the deck's and the board's", len(p.Frames))
	}
	if !p.YardWide() || len(p.Sources)+len(p.Declared)+len(p.Presets) != 0 || p.Setup != "" {
		t.Errorf("the pack carries more than its frames: %d flows, %d groups, %d crew, %d sources, %d declared, setup %q",
			len(p.Flows), len(p.Groups), len(p.Crew), len(p.Sources), len(p.Declared), p.Setup)
	}
}

// The frames' colours and type are the yardr design system's, copied as
// values, and each light theme sits under the reader's own setting; a colour
// that is not the system's, or a missing light value, fails here. The pairs
// are the system's tokens/colors.css and tokens/typography.css, resolved. The
// deck's own type tokens are not the system's: they are set against the slide,
// in container units, so that a slide reads the same at any width.
func TestPageFrameTokensAreTheDesignSystems(t *testing.T) {
	// The deck's and the board's light theme is also the one they print in,
	// since both are printed on paper.
	themes := map[string]string{
		pack.FrameKindPage:  "@media (prefers-color-scheme:light){:root{",
		pack.FrameKindDeck:  "@media (prefers-color-scheme:light),print{:root{",
		pack.FrameKindBoard: "@media (prefers-color-scheme:light),print{:root{",
	}
	for _, kind := range defaultKinds {
		css := frameElement(t, defaultFrame(t, kind), "style")
		dark, light := rootTokens(t, css)
		for name, want := range map[string]string{
			"--surface-app": "#161718", "--surface-raised": "#1C1D1F", "--surface-sunken": "#101112", "--surface-hover": "#232426",
			"--border-subtle": "#27282B", "--border-strong": "#333538",
			"--text-primary": "#E9E9EA", "--text-secondary": "#ABADB0", "--text-accent": "#E2794A", "--accent": "#D3602F", "--focus-ring": "#E2794A",
			"--font-sans":    `"IBM Plex Sans","Noto Sans","Cantarell","Segoe UI",system-ui,sans-serif`,
			"--font-mono":    `"IBM Plex Mono","JetBrains Mono","DejaVu Sans Mono",ui-monospace,monospace`,
			"--type-title":   "600 20px/28px var(--font-sans)",
			"--type-section": "600 16px/24px var(--font-sans)",
			"--type-body":    "400 16px/24px var(--font-sans)",
			"--type-label":   "500 14px/20px var(--font-sans)",
			"--type-meta":    "400 13px/18px var(--font-sans)",
			"--type-code":    "400 14px/20px var(--font-mono)",
			"color-scheme":   "dark",
		} {
			if dark[name] != want {
				t.Errorf("%s frame: dark %s = %q, want %q", kind, name, dark[name], want)
			}
		}
		for name, want := range map[string]string{
			"--surface-app": "#F7F7F6", "--surface-raised": "#FFFFFF", "--surface-sunken": "#EDEDEB", "--surface-hover": "#EDEDEB",
			"--border-subtle": "#E2E2DF", "--border-strong": "#CFCFCB",
			"--text-primary": "#161718", "--text-secondary": "#5B5E64", "--text-accent": "#8F3C19", "--focus-ring": "#B54E22",
			"color-scheme": "light",
		} {
			if light[name] != want {
				t.Errorf("%s frame: light %s = %q, want %q", kind, name, light[name], want)
			}
		}
		if !strings.Contains(css, themes[kind]) {
			t.Errorf("the %s frame's light theme does not follow the reader's own setting", kind)
		}
		if kind == pack.FrameKindPage {
			// The column is the worked page's 1120 px, fluid below it.
			if !regexp.MustCompile(`\.page\{[^}]*max-width:1120px`).MatchString(css) {
				t.Error("the page's column is not 1120px wide")
			}
		}
		if kind != pack.FrameKindDeck {
			continue
		}
		var scaled int
		for name, value := range dark {
			if !strings.HasPrefix(name, "--deck-") {
				continue
			}
			scaled++
			if !regexp.MustCompile(`^[1-9]00 \d+(?:\.\d+)?cqw/\d+(?:\.\d+)? var\(--font-(?:sans|mono)\)$`).MatchString(value) {
				t.Errorf("deck token %s = %q, want a weight, a size in cqw and a line height", name, value)
			}
		}
		if scaled != 6 {
			t.Errorf("the deck frame has %d --deck-* type tokens, want display, heading, lede, body, small and code", scaled)
		}
	}
}

// What a page is made in carries no way out: the page policies refuse every
// fetch but an inline one, so a frame that names a file, a font or a host
// would show the break at once, and a script that reaches for the network, a
// window or storage is not what a reader chose to run. The words the script
// may not hold are the ones a security review asks of it.
func TestPageFrameFetchesAndReachesNothing(t *testing.T) {
	for _, kind := range defaultKinds {
		frame := defaultFrame(t, kind)
		script := frameElement(t, frame, "script")
		if m := regexp.MustCompile(`(?i)\b(?:https?|wss?|ftp):|\burl\(|@import|\b(?:src|href|action|srcset|poster)\s*=|<(?:link|img|iframe|frame|object|embed|form|base|video|audio|source)\b|<meta[^>]+http-equiv`).FindString(frame); m != "" {
			t.Errorf("the %s frame names something to fetch or follow: %q", kind, m)
		}
		if m := regexp.MustCompile(`\b(?:fetch|XMLHttpRequest|WebSocket|EventSource|sendBeacon|Worker|SharedWorker|import|RTCPeerConnection|open|location|history|eval|Function|innerHTML|outerHTML|insertAdjacentHTML|write|postMessage|localStorage|sessionStorage|cookie|indexedDB|navigator|document\.domain)\b`).FindString(script); m != "" {
			t.Errorf("the %s frame's script reaches for %q", kind, m)
		}
	}
}

// With scripts off, every static open, a page reads whole: the frame hides
// nothing of its own. Only once its script has marked the document scripted
// may a rule hide, and the script hides only after that mark. A deck is read
// by stepping through it, and its speaker notes are the one thing it keeps
// off the screen with no script, since they are for whoever presents it and
// print after their slide; its script hides nothing at all, and only adds a
// counter and a notes panel. A board's script hides nothing either: it adds a
// button and lets the mouse drag the canvas.
func TestPageFrameReadsWholeWithScriptsOff(t *testing.T) {
	hides := regexp.MustCompile(`display:none|visibility:hidden|content-visibility:hidden|opacity:0(?:;|$)|clip-path|(?:^|[;\s])height:0(?:;|$)`)
	for _, kind := range defaultKinds {
		frame := defaultFrame(t, kind)
		exempt := map[string]bool{}
		switch kind {
		case pack.FrameKindDeck:
			// The notes, and the counter the script makes, which print leaves off.
			exempt[".notes"], exempt[".counter"] = true, true
		case pack.FrameKindBoard:
			// The button the script makes, which print leaves off.
			exempt[".fit"] = true
		}
		var scoped int
		for _, r := range cssRules(frameElement(t, frame, "style")) {
			if !hides.MatchString(strings.ReplaceAll(r.body, " ", "")) {
				continue
			}
			if kind == pack.FrameKindDeck &&
				r.selector == ".picture:has(>.notes)>:is(img,svg)" &&
				strings.Contains(strings.ReplaceAll(r.body, " ", ""), "height:0;min-height:100%") {
				continue
			}
			for _, sel := range strings.Split(r.selector, ",") {
				sel = strings.TrimSpace(sel)
				if !strings.Contains(sel, "[data-scripted]") && !exempt[sel] {
					t.Errorf("the %s frame's %s hides something with no script to have marked the document: it would hide for a reader whose page does not run", kind, sel)
				}
			}
			if !exempt[strings.TrimSpace(r.selector)] {
				scoped++
			}
		}
		script := frameElement(t, frame, "script")
		mark, hidden := strings.Index(script, "'data-scripted'"), strings.Index(script, ".hidden=")
		if kind != pack.FrameKindPage {
			if scoped != 0 || hidden >= 0 {
				t.Errorf("the %s frame hides %d things for a script, and its script hides at %d: it hides nothing", kind, scoped, hidden)
			}
			if mark < 0 || mark > strings.Index(script, "append(") {
				t.Errorf("the %s's script marks the document scripted at %d and first adds to the page after %d: the mark comes first", kind, mark, strings.Index(script, "append("))
			}
			continue
		}
		if scoped == 0 {
			t.Error("no rule hides a panel the script has hidden: a panel set hidden would show, or not be a panel at all")
		}
		if mark < 0 || hidden < mark {
			t.Errorf("the script marks the document scripted at %d and first hides at %d: the mark comes first", mark, hidden)
		}
	}
}

// The comment that opens the frame is what a page's author reads, so it names
// what the frame has, no more and no less: the tokens it declares, and the
// classes it styles or its script reads. It names the markers in words, since
// a marker written as a comment would end it.
func TestPageFrameCommentIsItsContract(t *testing.T) {
	// Beside the markers, what each frame's author must be told.
	told := map[string][]string{
		pack.FrameKindPage:  {"data-hl"},
		pack.FrameKindDeck:  {`<section class="slide`, `<aside class="notes">`, "needs an id of its own", "Space", "Print"},
		pack.FrameKindBoard: {`<section class="lane"`, `<section class="frame`, `<aside class="frame note"`, "h3", "needs an id of its own", "Keep to 200 frames at most", "first 200 alone", "lane's id is not a comment anchor", "data: address", "scripts off"},
	}
	// How many classes each contract names at least: a board's frame has its
	// lanes, frames and sizes alone, and its frames' contents are the author's own.
	atLeast := map[string]int{pack.FrameKindPage: 15, pack.FrameKindDeck: 15, pack.FrameKindBoard: 6}
	for _, kind := range defaultKinds {
		frame := defaultFrame(t, kind)
		comment := frameComment(t, frame)
		css, script := frameElement(t, frame, "style"), frameElement(t, frame, "script")
		if strings.Contains(comment, "yardr:title-") || strings.Contains(comment, "yardr:content-") {
			t.Errorf("the %s frame's comment writes a marker as a comment, which ends it there", kind)
		}
		for _, want := range append([]string{"yardr:title", "yardr:content"}, told[kind]...) {
			if !strings.Contains(comment, want) {
				t.Errorf("the %s frame's comment does not name %s", kind, want)
			}
		}
		var named []string
		for _, line := range strings.Split(comment, "\n") {
			if rest, ok := strings.CutPrefix(line, "Tokens:"); ok {
				named = strings.Fields(rest)
			}
		}
		dark, _ := rootTokens(t, css)
		var declared []string
		for name := range dark {
			if strings.HasPrefix(name, "--") {
				declared = append(declared, name)
			}
		}
		slices.Sort(named)
		slices.Sort(declared)
		if !slices.Equal(named, declared) {
			t.Errorf("the %s frame's comment names tokens %v, the frame declares %v", kind, named, declared)
		}
		classes := regexp.MustCompile(`(?:^|\s)\.([a-z]+)\b`).FindAllStringSubmatch(comment, -1)
		if len(classes) < atLeast[kind] {
			t.Fatalf("the %s frame's comment names %d classes: too few to be the contract", kind, len(classes))
		}
		for _, c := range classes {
			if !regexp.MustCompile(`\.` + c[1] + `\b`).MatchString(css + script) {
				t.Errorf("the %s frame's comment names .%s, which the frame neither styles nor reads", kind, c[1])
			}
		}
	}
}

// A hand-written fragment, written against that contract, makes a page: the
// title stands in the title element and the h1 once each, escaped, the
// fragment stands once, whole, and the page reads as a page to the yard,
// which tells a blob's type from its bytes. It also holds the fragment to
// what the frame asks of one: tabs that open with their own headings, the
// figures of a chart in a table beside it, and nothing hidden.
func TestPageFrameDressesTheTestFragment(t *testing.T) {
	frame := pageFrame(t)
	raw, err := os.ReadFile("testdata/pageframe-fragment.html")
	if err != nil {
		t.Fatal(err)
	}
	fragment := string(raw)
	const title = `Beads & depots, 14 days <draft>`
	page := dress(frame, fragment, title)
	const escaped = `Beads &amp; depots, 14 days &lt;draft&gt;`
	if n := strings.Count(page, "<title>"+escaped+"</title>"); n != 1 {
		t.Errorf("the title stands in %d title elements, want 1", n)
	}
	if n := strings.Count(page, "<h1>"+escaped+"</h1>"); n != 1 {
		t.Errorf("the title stands in %d h1 elements, want 1", n)
	}
	if strings.Contains(page, "<!--yardr:") || strings.Count(page, fragment) != 1 {
		t.Error("a marker is left in the page, or the fragment is not there once, whole")
	}
	if got := http.DetectContentType([]byte(page)); got != "text/html; charset=utf-8" {
		t.Errorf("the page reads as %s to the yard, not as a page", got)
	}
	if regexp.MustCompile(`\shidden[\s>=]`).MatchString(fragment) {
		t.Error("the fragment hides something of its own: a reader whose page does not run would never see it")
	}
	if n := strings.Count(fragment, `<section class="tab">`); n != len(regexp.MustCompile(`<section class="tab">\s*<h[234]>`).FindAllString(fragment, -1)) || n < 2 {
		t.Errorf("%d tabs, and not every one opens with its own heading", n)
	}
	// Every mark of a chart is also a row of a table, so the chart is not the
	// only place its figures are.
	rows := regexp.MustCompile(`<tr data-hl="([^"]+)"`).FindAllStringSubmatch(fragment, -1)
	marks := regexp.MustCompile(`<(?:rect|circle) class="bar" data-hl="([^"]+)"`).FindAllStringSubmatch(fragment, -1)
	if len(rows) == 0 || len(marks) == 0 {
		t.Fatal("the fragment has no charted figures, or no rows holding them")
	}
	for _, m := range marks {
		if !strings.Contains(fragment, `<tr data-hl="`+m[1]+`"`) {
			t.Errorf("a mark of key %s has no row of figures", m[1])
		}
	}
	if figs, caps, boxes := strings.Count(fragment, `<figure class="chart">`), strings.Count(fragment, "<figcaption>"), strings.Count(fragment, `<svg viewBox="`); figs != caps || figs != boxes || figs == 0 {
		t.Errorf("%d charts, %d captions, %d svgs with a viewBox: each chart has one of each", figs, caps, boxes)
	}
	// What the fragment writes against is what the comment names.
	comment := frameComment(t, frame)
	for _, m := range regexp.MustCompile(`class="([^"]+)"`).FindAllStringSubmatch(fragment, -1) {
		for _, class := range strings.Fields(m[1]) {
			if !regexp.MustCompile(`\.` + class + `\b`).MatchString(comment) {
				t.Errorf("the fragment uses class %s, which the frame's comment does not name", class)
			}
		}
	}
}

// The deck frame declares mandatory snapping and always-stops for slides,
// sizes text against the 16:9 slide, and prints each slide on its own page
// with its notes after it. Gestures remain browser-defined; these declarations
// do not promise how far a gesture moves. Each is held here because a tidy-up
// could drop it with nothing else failing.
func TestDeckFrameSnapsAndPrints(t *testing.T) {
	css := frameElement(t, defaultFrame(t, pack.FrameKindDeck), "style")
	screen, print, ok := strings.Cut(css, "@media print{")
	if !ok {
		t.Fatal("the deck frame has no print rules")
	}
	for selector, want := range map[string]map[string]string{
		"html":       {"scroll-snap-type": "y mandatory"},
		".slide":     {"scroll-snap-align": "start", "scroll-snap-stop": "always", "container-type": "size", "height": "100dvh"},
		".notes":     {"display": "none"},
		".section>p": {"font": "var(--deck-lede)", "color": "var(--text-secondary)"},
	} {
		got := ruleFor(t, screen, selector)
		for name, value := range want {
			if got[name] != value {
				t.Errorf("%s { %s } = %q, want %q", selector, name, got[name], value)
			}
		}
	}
	// A browser with no dynamic viewport units still gets a band of the screen's height.
	if !strings.Contains(strings.ReplaceAll(screen, " ", ""), "height:100vh;height:100dvh") {
		t.Error("the slide's band has no 100vh before its 100dvh, for a browser that does not know dvh")
	}
	if !regexp.MustCompile(`@page\s*\{\s*size:\s*1280px 720px;\s*margin:\s*0\s*\}`).MatchString(screen) {
		t.Error("the deck frame does not set the printed page to a slide's size, 1280px by 720px, with no margin")
	}
	// A printed slide is a 16:9 box of the printed width, on whatever paper it
	// is printed, with its spacers in proportion, one to a page and its notes
	// on the next, though they were written first: order puts them there in a
	// slide's flex column, and in the grid a two-columns slide with notes
	// prints as. No space follows the notes' last line, which could leave an
	// empty page. WebKit takes no page break on a flex item, so there a slide
	// with notes is a block and its chart has a height of its own, and a slide
	// with none is cut off at 16:9 as on screen. Notes written first take no
	// break there, and no spacer follows the notes.
	_, webkit, ok := strings.Cut(print, "@supports (font:-apple-system-body){")
	if !ok {
		t.Fatal("the deck frame has no print rules for WebKit")
	}
	chrome, _, ok := strings.Cut(print, "@supports (font:-apple-system-body){")
	if !ok {
		t.Fatal("the deck frame has no print rules for WebKit")
	}
	for _, c := range []struct {
		css, selector string
		want          map[string]string
	}{
		{print, ".slide", map[string]string{"height": "auto", "min-height": "56.25cqw", "break-after": "page", "scroll-snap-align": "none"}},
		{print, ".slide::before,.slide::after", map[string]string{"height": "3.375cqw"}},
		{print, ".notes", map[string]string{"display": "block", "break-before": "page", "order": "1", "padding": "48px 64px 0"}},
		{print, ".notes>:last-child", map[string]string{"margin-bottom": "0"}},
		{print, ".notes>:last-child :last-child", map[string]string{"margin-bottom": "0"}},
		{print, ".two-columns:has(>.notes)", map[string]string{"display": "grid", "grid-template-columns": "1fr 1fr", "align-content": "start"}},
		{print, ".two-columns:has(>.notes)::before,.two-columns:has(>.notes)::after,.two-columns:has(>.notes)>:not(div)", map[string]string{"grid-column": "1/-1"}},
		{print, ".two-columns:has(>.notes)>div:nth-of-type(even)", map[string]string{"justify-self": "end"}},
		{chrome, ".slide:has(>.notes):not(.two-columns,.bullets)", map[string]string{"display": "grid", "grid-template-columns": "0 minmax(0,1fr)", "grid-template-rows": "auto minmax(0,1fr) auto auto", "min-height": "0"}},
		{chrome, ".slide:has(>.notes):not(.two-columns,.bullets)::before", map[string]string{"grid-area": "1/1/4/2", "height": "calc(56.25cqw - 1px)"}},
		{chrome, ".slide:has(>.notes):not(.two-columns,.bullets)>.notes", map[string]string{"grid-row": "4"}},
		{webkit, ".slide:not(:has(.notes))", map[string]string{"height": "56.25cqw", "overflow": "hidden"}},
		{webkit, ".slide:has(.notes),.slide:has(.notes)::before,.slide:has(.notes)::after", map[string]string{"display": "block"}},
		{webkit, ".slide:has(.notes)::after", map[string]string{"height": "auto"}},
		{webkit, ".figure:has(.notes)>.chart", map[string]string{"height": "38cqw"}},
		{webkit, ".slide>.notes:first-child", map[string]string{"break-before": "auto"}},
	} {
		got := ruleFor(t, c.css, c.selector)
		for name, value := range c.want {
			if got[name] != value {
				t.Errorf("printed %s { %s } = %q, want %q", c.selector, name, got[name], value)
			}
		}
	}
	// Type in a slide is in container units or the deck tokens, which are, and
	// never in a size of the screen's: a slide that reads the same at any width
	// has no px in its type. What is not a slide's text is let off: the body,
	// the counter and the notes (a page of a document), and an svg's text,
	// which scales with its viewBox.
	unscaled := map[string]bool{"body": true, ".counter": true, ".notes": true, ".notes::before": true, ".chart text": true, ".show-notes .slide[data-current] .notes": true}
	for _, r := range cssRules(css) {
		if r.selector == ":root" || unscaled[r.selector] {
			continue
		}
		for name, value := range declarations(r.body) {
			if (name == "font" || name == "font-size") && regexp.MustCompile(`\d(?:px|pt|rem)\b|var\(--type-`).MatchString(value) {
				t.Errorf("%s sets %s: %s, which does not scale with the slide: use the --deck-* tokens or container units", r.selector, name, value)
			}
		}
	}
}

// dressedFragment is testdata's fragment for a kind of page, made into a page
// by Dress in the default frame of that kind: the title stands in the title
// element and the h1 once each, escaped, the fragment stands once, whole, and
// the yard reads the page as one of its kind. The fragment hides nothing of its
// own, and writes no class the frame's comment does not name.
func dressedFragment(t *testing.T, kind string) string {
	t.Helper()
	text := defaultFrame(t, kind)
	raw, err := os.ReadFile("testdata/" + kind + "-fragment.html")
	if err != nil {
		t.Fatal(err)
	}
	fragment := string(raw)
	frame := pack.ResolvedFrame{Pack: packs.PageFrame, File: "frames/" + kind + ".html", Bytes: []byte(text), Kind: kind}
	const title = `Beads & depots, 14 days <draft>`
	got, err := pack.Dress(frame, raw, title)
	if err != nil {
		t.Fatal(err)
	}
	page := string(got)
	const escaped = `Beads &amp; depots, 14 days &lt;draft&gt;`
	if n := strings.Count(page, "<title>"+escaped+"</title>"); n != 1 {
		t.Errorf("the title stands in %d title elements, want 1", n)
	}
	if n := strings.Count(page, "<h1>"+escaped+"</h1>"); n != 1 {
		t.Errorf("the title stands in %d h1 elements, want 1", n)
	}
	if strings.Contains(page, "<!--yardr:") || strings.Count(page, fragment) != 1 {
		t.Error("a marker is left in the page, or the fragment is not there once, whole")
	}
	if typ := http.DetectContentType(got); typ != "text/html; charset=utf-8" {
		t.Errorf("the page reads as %s to the yard, not as a page", typ)
	}
	if read := source.PageKindOf(got); read != kind {
		t.Errorf("the yard reads the page as a %q, want a %s", read, kind)
	}
	if regexp.MustCompile(`\shidden[\s>=]`).MatchString(fragment) {
		t.Error("the fragment hides something of its own: a reader whose page does not run would never see it")
	}
	// What the fragment writes against is what the comment names. A slide's own
	// class is named in the comment as the element's, not as a layout.
	comment := frameComment(t, text)
	for _, m := range regexp.MustCompile(`class="([^"]+)"`).FindAllStringSubmatch(fragment, -1) {
		for _, class := range strings.Fields(m[1]) {
			if class != "slide" && !regexp.MustCompile(`\.`+class+`\b`).MatchString(comment) {
				t.Errorf("the fragment uses class %s, which the frame's comment does not name", class)
			}
		}
	}
	return fragment
}

// A deck written against the deck frame's contract makes a page that the yard
// reads as a deck, with one slide for each id: the fixture uses every layout
// and the notes, and so holds the frame's comment to what a deck's author is
// told. A slide that lost its id is refused by name.
func TestDeckFrameDressesTheTestFragment(t *testing.T) {
	text, fragment := defaultFrame(t, pack.FrameKindDeck), dressedFragment(t, pack.FrameKindDeck)
	frame := pack.ResolvedFrame{Pack: packs.PageFrame, File: "frames/deck.html", Bytes: []byte(text), Kind: pack.FrameKindDeck}
	const title = "A deck"

	// A deck is slides and nothing else, each with an id of its own.
	slides := regexp.MustCompile(`<section class="slide[^"]*" id="([^"]+)"`).FindAllStringSubmatch(fragment, -1)
	if n := strings.Count(fragment, "<section"); n != len(slides) || n < 8 {
		t.Fatalf("%d sections and %d with a slide class and an id: every one of at least 8 is a slide with an id", n, len(slides))
	}
	seen := map[string]bool{}
	for _, m := range slides {
		if seen[m[1]] {
			t.Errorf("the id %s stands for two slides", m[1])
		}
		seen[m[1]] = true
	}
	for _, layout := range []string{"title", "section", "bullets", "two-columns", "figure", "quote", "picture"} {
		if !regexp.MustCompile(`<section class="slide(?: [^"]*)?\b` + layout + `\b`).MatchString(fragment) {
			t.Errorf("no slide of the fixture has the layout %s: the frame's layouts are each drawn", layout)
		}
	}
	if !strings.Contains(fragment, `<aside class="notes">`) {
		t.Error("no slide of the fixture has speaker notes")
	}

	// The fifth slide without its id is refused, and named.
	bare := strings.Replace(fragment, ` id="`+slides[4][1]+`"`, "", 1)
	if _, err := pack.Dress(frame, []byte(bare), title); err == nil || !strings.Contains(err.Error(), "a slide with no id, slide 5 at line") {
		t.Errorf("a deck with its fifth slide's id taken out = %v, want a refusal that names slide 5", err)
	}
}

// A board's frames are boxes the sizes of the devices they draw, which scroll
// what does not fit rather than cut it off; a lane sets its frames side by
// side, the canvas is as wide as the widest lane, and a sized frame's name
// stands above its box, outside it. Each is held here because a tidy-up could
// drop it with nothing else failing.
func TestBoardFrameSizesAndLaysOutItsFrames(t *testing.T) {
	css := frameElement(t, defaultFrame(t, pack.FrameKindBoard), "style")
	for selector, want := range map[string]map[string]string{
		".board":                           {"width": "max-content", "min-width": "100%"},
		".lane":                            {"display": "grid", "grid-auto-flow": "column", "grid-auto-columns": "max-content"},
		".phone,.tablet,.desktop":          {"overflow": "auto"},
		".phone>h3,.tablet>h3,.desktop>h3": {"position": "absolute"},
		".phone":                           {"width": "390px", "height": "844px"},
		".tablet":                          {"width": "820px", "height": "1180px"},
		".desktop":                         {"width": "1280px", "height": "800px"},
		".note":                            {"width": "320px"},
	} {
		got := ruleFor(t, css, selector)
		for name, value := range want {
			if got[name] != value {
				t.Errorf("%s { %s } = %q, want %q", selector, name, got[name], value)
			}
		}
	}
	// A note is as tall as its words, and a frame of no size as large as what it
	// holds: neither rule may set a size the other rules have not. Nor may a
	// frame scroll where its name is laid out in it, which would cut the name.
	for _, selector := range []string{".frame", ".note"} {
		got := ruleFor(t, css, selector)
		if got["height"] != "" || got["overflow"] != "" || selector == ".frame" && got["width"] != "" {
			t.Errorf("%s sets width %q, height %q and overflow %q: a note is as tall as its words and a frame with no size class as large as what it holds, and its name is not cut off", selector, got["width"], got["height"], got["overflow"])
		}
	}
}

// A board written against the board frame's contract makes a page the yard
// reads as a board: two lanes of five frames, of every size, a note and a
// picture, each with an id of its own. A frame or a lane that lost its id is
// refused by name.
func TestBoardFrameDressesTheTestFragment(t *testing.T) {
	fragment := dressedFragment(t, pack.FrameKindBoard)
	lanes := regexp.MustCompile(`<section class="lane" id="([^"]+)"`).FindAllStringSubmatch(fragment, -1)
	frames := regexp.MustCompile(`<(?:section|aside) class="frame([^"]*)" id="([^"]+)"`).FindAllStringSubmatch(fragment, -1)
	if len(lanes) != 2 || len(frames) != 5 || strings.Count(fragment, "<h3>") != 5 {
		t.Fatalf("%d lanes, %d frames and %d names: want 2 lanes and 5 frames, each with an id and an h3", len(lanes), len(frames), strings.Count(fragment, "<h3>"))
	}
	seen := map[string]bool{}
	sizes := map[string]bool{}
	for _, m := range append(lanes, frames...) {
		id := m[len(m)-1]
		if seen[id] {
			t.Errorf("the id %s stands for two elements", id)
		}
		seen[id] = true
	}
	for _, m := range frames {
		sizes[strings.TrimSpace(m[1])] = true
	}
	for _, size := range []string{"phone", "tablet", "desktop", "note", ""} {
		if !sizes[size] {
			t.Errorf("no frame of the fixture has the size %q: each is drawn", size)
		}
	}
	if !strings.Contains(fragment, "data:image/") {
		t.Error("no frame of the fixture holds a data: picture")
	}

	// The second frame or lane without its id is refused, and named.
	text := defaultFrame(t, pack.FrameKindBoard)
	frame := pack.ResolvedFrame{Pack: packs.PageFrame, File: "frames/board.html", Bytes: []byte(text), Kind: pack.FrameKindBoard}
	for want, id := range map[string]string{
		"a frame with no id, frame 2 at line": frames[1][2],
		"a lane with no id, lane 2 at line":   lanes[1][1],
	} {
		bare := strings.Replace(fragment, ` id="`+id+`"`, "", 1)
		if _, err := pack.Dress(frame, []byte(bare), "A board"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("a board with the id %s taken out = %v, want a refusal with %q", id, err, want)
		}
	}
}
