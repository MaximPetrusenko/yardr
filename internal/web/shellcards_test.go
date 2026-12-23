package web_test

import (
	"context"
	"encoding/json"
	"html"
	"maps"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"yardr.dev/yardr/internal/store"
)

// The footplate row's sentence, which the page says too.
const shellCardsSentence = "The yardmaster may ask you to run a shell command on this yard's machine. You see the whole command before you approve it. The yard cannot check what it does."

// shellCardsRow is the Shell cards row of a Config page, unescaped, "" where
// the page draws none.
func shellCardsRow(body string) string { return switchRow(body, "Shell cards") }

// switchRow is the row of a Config page under name, as shellCardsRow.
func switchRow(body, name string) string {
	_, rest, found := strings.Cut(squash(body), `<section class="wv-block" aria-label="`+name+`">`)
	if !found {
		return ""
	}
	row, _, _ := strings.Cut(rest, "</section>")
	return html.UnescapeString(row)
}

// shellCardsJSON is the switch as /config's JSON tells it, nil where the page
// tells none.
func shellCardsJSON(t *testing.T, body string) *struct{ Switch, Elsewhere string } {
	t.Helper()
	var page struct {
		ShellCards *struct{ Switch, Elsewhere string } `json:"shell_cards"`
	}
	if err := json.Unmarshal([]byte(body), &page); err != nil {
		t.Fatalf("the JSON of /config: %v:\n%s", err, body)
	}
	return page.ShellCards
}

// The Config hub shows an operator the switches beside the delegation switch.
// A member sees no row, a switch changes alone, and turning a weighty one on
// takes the one-use fresh sign-in the delegation switch uses too.
func TestWebSwitches(t *testing.T) {
	t.Parallel()
	y := newApproveYard(t, true)
	ctx := context.Background()
	jo, sam := y.token("jo@example.net"), y.token("sam@example.net")

	{
		// stand checks the three switches as the store holds them, shell_cards
		// unset throughout.
		stand := func(when, general, upgrade string) {
			t.Helper()
			s, err := y.st.Settings(ctx)
			must(t, err)
			if s[store.ShellCardsSetting] != "" || s[store.GeneralCardsSetting] != general || s[store.AutoUpgradeSetting] != upgrade {
				t.Fatalf("%s the switches read %q, %q and %q, want them unset, %q and %q", when,
					s[store.ShellCardsSetting], s[store.GeneralCardsSetting], s[store.AutoUpgradeSetting], general, upgrade)
			}
		}
		turn := func(key, action, token string) resp {
			t.Helper()
			return y.post("/config/switch/"+key, token, url.Values{"action": {action}})
		}
		// row checks the row under name: its state, the button for the other
		// one, posting to the switch's own route, and whether it asks a sign-in.
		row := func(name, key, help, state string, signIn bool) {
			t.Helper()
			body := y.getNoFollow("/config", jo).body
			got, class, other := switchRow(body, name), "wv-state", "on"
			if state == "on" {
				class, other = "wv-state wv-state--on", "off"
			}
			for _, want := range []string{`<p class="wv-setting__name">` + name + `</p>`, help,
				`<span class="` + class + `">` + state + `</span><form method="post" action="/config/switch/` + key + `" hx-post="/config/switch/` + key + `"`,
				`name="action" value="` + other + `">Turn ` + other + `</button></form>`} {
				if !strings.Contains(got, want) {
					t.Errorf("the %s row lacks %q:\n%s", name, want, got)
				}
			}
			if strings.Contains(got, "fresh sign-in") != signIn {
				t.Errorf("the %s row says a fresh sign-in, want it said: %v:\n%s", name, signIn, got)
			}
		}
		const generalHelp = "The yardmaster may ask you to run a yardr command that has no card of its own. You see the whole command before you approve it. The yard cannot check what it does."
		const noticesHelp = "The yard mails you when a new release of yardr is out. It installs nothing."

		row("General cards", "general_cards", generalHelp, "on", false)
		row("Upgrade notices", "auto_upgrade", noticesHelp, "off", false)
		var page struct {
			Shell   map[string]string `json:"shell_cards"`
			General map[string]string `json:"general_cards"`
			Notices map[string]string `json:"upgrade_notices"`
		}
		must(t, json.Unmarshal([]byte(y.getNoFollow("/config", jo, "Accept", "application/json").body), &page))
		on, off := map[string]string{"switch": "on"}, map[string]string{"switch": "off"}
		if !maps.Equal(page.Shell, off) || !maps.Equal(page.General, on) || !maps.Equal(page.Notices, off) {
			t.Errorf("the JSON of /config tells the switches %v, want off, on and off", page)
		}

		// A member, whatever they post, and a key that is no switch.
		if r := y.getNoFollow("/config", sam, "Accept", "application/json"); strings.Contains(r.body, "general_cards") || strings.Contains(r.body, "upgrade_notices") {
			t.Errorf("the JSON of /config as sam tells a switch:\n%s", r.body)
		}
		for _, c := range []struct{ key, say string }{{"general_cards", "general cards are the operator&#39;s to turn on and off"}, {"auto_upgrade", "upgrade notices are the operator&#39;s to turn on and off"}} {
			for _, action := range []string{"on", "off"} {
				if r := turn(c.key, action, y.token("sam@example.net", authAt(time.Now().Add(5*time.Second)))); r.status != http.StatusOK || !strings.Contains(r.body, c.say) {
					t.Errorf("sam turns %s %s: %d:\n%s", c.key, action, r.status, r.body)
				}
			}
		}
		for _, key := range []string{"operator", "upgrade_notices", "yardmaster_delegation"} {
			if r := turn(key, "on", jo); r.status != http.StatusNotFound {
				t.Errorf("turning %s on: %d, want no such switch:\n%s", key, r.status, r.body)
			}
		}
		stand("after the refusals", "", "")

		// Upgrade notices go on and off under the standing login.
		for _, c := range []struct{ action, reads string }{{"on", "notify"}, {"off", "off"}, {"on", "notify"}} {
			if r := turn("auto_upgrade", c.action, jo); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" {
				t.Fatalf("turning upgrade notices %s: %d %q:\n%s", c.action, r.status, r.header.Get("Location"), r.body)
			}
			stand("with upgrade notices turned "+c.action, "", c.reads)
		}
		row("Upgrade notices", "auto_upgrade", noticesHelp, "on", false)

		// General cards go off under it, and on only after the sign-in, whose
		// state turns that switch on and no other.
		if r := turn("general_cards", "off", jo); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" {
			t.Fatalf("turning general cards off: %d %q:\n%s", r.status, r.header.Get("Location"), r.body)
		}
		stand("with general cards off", "false", "notify")
		row("General cards", "general_cards", generalHelp, "off", true)
		r := turn("general_cards", "on", jo)
		loc, err := url.Parse(r.header.Get("Location"))
		if r.status != http.StatusSeeOther || err != nil || loc.Path != "/edge/reauth" {
			t.Fatalf("turning general cards on: %d %q, want the gateway re-authentication", r.status, r.header.Get("Location"))
		}
		back := loc.Query().Get("return_to")
		if r := y.getNoFollow(back, jo); !strings.Contains(r.body, "not fresh") || !strings.Contains(r.body, "Turn general cards on again") {
			t.Errorf("the return with no fresh sign-in: %d:\n%s", r.status, r.body)
		}
		stand("before the fresh sign-in", "false", "notify")
		if r := y.getNoFollow(back, y.token("jo@example.net", authAt(time.Now().Add(5*time.Second)))); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" {
			t.Fatalf("the fresh return: %d %q:\n%s", r.status, r.header.Get("Location"), r.body)
		}
		stand("after the fresh sign-in", "true", "notify")

		// Off a hosted yard neither has a control, and a POST writes nothing.
		must(t, y.st.SetSetting(ctx, store.HostedSetting, "false", "jo"))
		body := y.getNoFollow("/config", jo).body
		for _, c := range []struct{ name, key, value string }{{"General cards", "general_cards", "false"}, {"Upgrade notices", "auto_upgrade", "off"}} {
			say := "Turn it off in footplate's settings or on the yard's machine with yardr settings set " + c.key + " " + c.value
			if got := switchRow(body, c.name); !strings.Contains(got, say) || strings.Contains(got, "<form") {
				t.Errorf("the %s row off a hosted yard lacks %q, or draws a control:\n%s", c.name, say, got)
			}
			if r := turn(c.key, "off", jo); r.status != http.StatusOK || !strings.Contains(html.UnescapeString(r.body), say) {
				t.Errorf("turning %s off, off a hosted yard: %d:\n%s", c.key, r.status, r.body)
			}
		}
		stand("off a hosted yard", "true", "notify")
		must(t, y.st.SetSetting(ctx, store.HostedSetting, "true", "jo"))
	}
	signedIn := func(email string) string { return y.token(email, authAt(time.Now().Add(5*time.Second))) }
	const post = "/config/switch/shell_cards"
	reads := func() string {
		t.Helper()
		s, err := y.st.Settings(ctx)
		must(t, err)
		return s[store.ShellCardsSetting]
	}
	others := func() map[string]string {
		t.Helper()
		s, err := y.st.Settings(ctx)
		must(t, err)
		delete(s, store.ShellCardsSetting)
		return s
	}
	before := others()
	head, err := y.st.Head(ctx)
	must(t, err)
	writes := func() (out []store.Event) {
		t.Helper()
		evs, err := y.st.EventsSince(ctx, head, 1000)
		must(t, err)
		for _, e := range evs {
			if e.Kind == "setting_changed" && e.Data["key"] == store.ShellCardsSetting {
				out = append(out, e)
			}
		}
		return out
	}
	// raise asks to turn it on as token, and says where the gateway is to
	// return, which must be one-use state of the delegation's own route.
	raise := func(token string, headers ...string) string {
		t.Helper()
		r := y.post(post, token, url.Values{"action": {"on"}}, headers...)
		loc, err := url.Parse(r.header.Get("Location"))
		if r.status != http.StatusSeeOther || err != nil || loc.Path != "/edge/reauth" {
			t.Fatalf("turning it on: %d %q, want the gateway re-authentication:\n%s", r.status, r.header.Get("Location"), r.body)
		}
		back := loc.Query().Get("return_to")
		if !strings.HasPrefix(back, "/config/delegation/fresh/") {
			t.Fatalf("the return is %q, want one-use state on the toggles' return", back)
		}
		return back
	}

	// Unset, it reads as off, and the row says so: the app's sentence, that
	// turning it on takes a fresh sign-in, and the button for the other
	// state, beside the delegation switch's row.
	r := y.getNoFollow("/config", jo)
	row := shellCardsRow(r.body)
	for _, want := range []string{
		`<p class="wv-setting__name">Shell cards</p>`, shellCardsSentence, "Turning it on takes a fresh sign-in.",
		`<span class="wv-state">off</span><form method="post" action="/config/switch/shell_cards"`,
		`<button class="wv-btn" type="submit" name="action" value="on">Turn on</button></form>`,
	} {
		if !strings.Contains(row, want) {
			t.Errorf("GET /config as jo: the Shell cards row lacks %q:\n%s", want, row)
		}
	}
	if strings.Contains(row, `value="off"`) || strings.Contains(row, "footplate") || !strings.Contains(r.body, "Yardmaster for the operator") {
		t.Errorf("GET /config as jo: the row offers off or names footplate, or the delegation row is gone:\n%s", r.body)
	}
	if got := shellCardsJSON(t, y.getNoFollow("/config", jo, "Accept", "application/json").body); got == nil || got.Switch != "off" || got.Elsewhere != "" {
		t.Errorf("the JSON of /config as jo tells the switch %+v, want off with nowhere else", got)
	}

	// A member sees no row and no word of the switch, in the page or its JSON.
	if r := y.getNoFollow("/config", sam); shellCardsRow(r.body) != "" || strings.Contains(r.body, "Shell cards") || strings.Contains(r.body, "shell_cards") {
		t.Errorf("GET /config as sam shows the switch:\n%s", r.body)
	}
	if got := shellCardsJSON(t, y.getNoFollow("/config", sam, "Accept", "application/json").body); got != nil {
		t.Errorf("the JSON of /config as sam tells the switch %+v", got)
	}
	// A member's POST is refused whatever it names, even under a sign-in
	// that is fresh, and writes nothing.
	for _, token := range []string{sam, signedIn("sam@example.net")} {
		for _, action := range []string{"on", "off", "banana"} {
			if r := y.post(post, token, url.Values{"action": {action}}); r.status != http.StatusOK ||
				!strings.Contains(squash(r.body), `<p class="wv-callout">shell cards are the operator&#39;s to turn on and off</p></header>`) {
				t.Errorf("sam turns it %s: %d:\n%s", action, r.status, r.body)
			}
		}
	}
	// A page of another site cannot turn it as the operator, and neither can
	// a request that names no origin.
	for _, origin := range []string{"https://evil.example.net", ""} {
		if r := y.post(post, jo, url.Values{"action": {"off"}}, "Origin", origin); r.status != http.StatusForbidden || !strings.Contains(r.body, "only from its own pages") {
			t.Errorf("jo's POST from the origin %q: %d:\n%s", origin, r.status, r.body)
		}
	}
	// A word that names no change is refused, and an empty one too.
	for _, action := range []string{"banana", "toggle", "true", ""} {
		if r := y.post(post, jo, url.Values{"action": {action}}); r.status != http.StatusOK || !strings.Contains(r.body, `class="wv-callout"`) {
			t.Errorf("jo posts the action %q: %d:\n%s", action, r.status, r.body)
		}
	}
	if got := reads(); got != "" || len(writes()) != 0 {
		t.Fatalf("the refusals set the switch to %q and wrote %+v", got, writes())
	}

	// On without a fresh sign-in starts one, bound to the switch, and writes
	// nothing; a return under a standing login is not fresh, and says what to
	// do again in the switch's own words.
	back := raise(jo)
	if r := y.getNoFollow(back, jo); r.status != http.StatusOK || !strings.Contains(r.body, "not fresh") || !strings.Contains(r.body, "Turn shell cards on again") || reads() != "" {
		t.Fatalf("the return with no fresh sign-in: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	// Another user's fresh sign-in does not spend it.
	if r := y.getNoFollow(back, signedIn("sam@example.net")); !strings.Contains(r.body, "raised for something else") || reads() != "" {
		t.Fatalf("a member's return of the operator's state: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	// A callback challenged while hosted must not turn it on after the
	// operator has moved the yard off-hosted, and says where it is changed.
	must(t, y.st.SetSetting(ctx, store.HostedSetting, "false", "jo"))
	if r := y.getNoFollow(back, signedIn("jo@example.net")); !strings.Contains(r.body, "in footplate&#39;s settings") || !strings.Contains(r.body, "yardr settings set shell_cards true") || reads() != "" {
		t.Fatalf("the hosted callback after the yard moved off-hosted: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	must(t, y.st.SetSetting(ctx, store.HostedSetting, "true", "jo"))

	// With the witness it turns on once, as the operator, and the row says so.
	back = raise(jo)
	fresh := signedIn("jo@example.net")
	if r := y.getNoFollow(back, fresh); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" || reads() != "true" {
		t.Fatalf("the fresh return: %d %q, the switch reads %q:\n%s", r.status, r.header.Get("Location"), reads(), r.body)
	}
	if evs := writes(); len(evs) != 1 || evs[0].Actor != "jo" || evs[0].Data["value"] != "true" {
		t.Fatalf("turning it on wrote %+v, want one change by jo to true", evs)
	}
	if r := y.getNoFollow(back, fresh); !strings.Contains(r.body, "used already") || !strings.Contains(r.body, "raise delegation or turn the switch on again") || len(writes()) != 1 {
		t.Errorf("replaying the return: %d:\n%s", r.status, r.body)
	}
	r = y.getNoFollow("/config", jo)
	row = shellCardsRow(r.body)
	if !strings.Contains(row, `<span class="wv-state wv-state--on">on</span><form method="post" action="/config/switch/shell_cards"`) ||
		!strings.Contains(row, `<button class="wv-btn" type="submit" name="action" value="off">Turn off</button></form>`) ||
		strings.Contains(row, "Turning it on takes a fresh sign-in.") || strings.Contains(row, `value="on"`) {
		t.Errorf("GET /config after on: the row is not the one of a switch that is on:\n%s", row)
	}
	if got := shellCardsJSON(t, y.getNoFollow("/config", jo, "Accept", "application/json").body); got == nil || got.Switch != "on" {
		t.Errorf("the JSON of /config after on tells the switch %+v, want on", got)
	}

	// Off takes the operator check alone, with the standing login. The
	// session that signed in a moment ago is a strong one inside the window,
	// so on goes at once under that token and not under the standing one.
	if r := y.post(post, jo, url.Values{"action": {"off"}}); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" || reads() != "false" {
		t.Fatalf("jo turns it off: %d %q, the switch reads %q:\n%s", r.status, r.header.Get("Location"), reads(), r.body)
	}
	if r := y.post(post, fresh, url.Values{"action": {"on"}}); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" || reads() != "true" {
		t.Fatalf("turning it on inside the window it signed in: %d %q, the switch reads %q:\n%s", r.status, r.header.Get("Location"), reads(), r.body)
	}
	if r := y.post(post, jo, url.Values{"action": {"off"}}); r.status != http.StatusSeeOther || reads() != "false" {
		t.Fatalf("jo turns it off again: %d, the switch reads %q", r.status, reads())
	}
	raise(jo)
	if got := reads(); got != "false" {
		t.Fatalf("a standing login turned it on: the switch reads %q", got)
	}
	if evs := writes(); len(evs) != 4 || evs[3].Data["value"] != "false" {
		t.Fatalf("the switch wrote %+v, want on, off, on, off", evs)
	}
	if after := others(); !maps.Equal(before, after) {
		t.Errorf("the switch changed other settings: %v -> %v", before, after)
	}

	// Raised for the delegation, a sign-in returns through the same route and
	// raises the delegation alone; the switch stays where it stood.
	must(t, y.st.SetSetting(ctx, store.DelegationSetting, "off", "jo"))
	r = y.post("/config/delegation", jo, url.Values{"action": {"mail"}})
	loc, err := url.Parse(r.header.Get("Location"))
	if r.status != http.StatusSeeOther || err != nil || loc.Path != "/edge/reauth" {
		t.Fatalf("raising the delegation: %d %q", r.status, r.header.Get("Location"))
	}
	if r := y.getNoFollow(loc.Query().Get("return_to"), signedIn("jo@example.net")); r.status != http.StatusSeeOther || r.header.Get("Location") != "/config" {
		t.Fatalf("the delegation's return: %d %q:\n%s", r.status, r.header.Get("Location"), r.body)
	}
	if s, err := y.st.Settings(ctx); err != nil || s[store.DelegationSetting] != "mail" || s[store.ShellCardsSetting] != "false" {
		t.Errorf("after the delegation's return the delegation reads %q and the switch %q, want mail and false: %v", s[store.DelegationSetting], s[store.ShellCardsSetting], err)
	}

	// Behind the edge's base path the sign-in returns under it, for a form
	// and for htmx.
	for _, hx := range []bool{false, true} {
		headers := []string{"X-Forwarded-Prefix", "/y/t"}
		if hx {
			headers = append(headers, "HX-Request", "true")
		}
		r := y.post(post, jo, url.Values{"action": {"on"}}, headers...)
		to := r.header.Get("Location")
		if hx {
			to = r.header.Get("HX-Redirect")
		}
		loc, err := url.Parse(to)
		if err != nil || loc.Path != "/edge/reauth" || !strings.HasPrefix(loc.Query().Get("return_to"), "/y/t/config/delegation/fresh/") {
			t.Errorf("turning it on under /y/t (htmx %v): %d %q", hx, r.status, to)
		}
	}
}

// Where this window cannot change the switch, off a hosted yard and on a
// hosted one the view has no gateway for, the row says where it stands and
// where it is changed and draws no control; a POST of the operator's writes
// nothing and says the same, turning it on or off.
func TestWebShellCardsElsewhere(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	const post = "/config/switch/shell_cards"
	const turnOn = "Turn it on in footplate's settings or on the yard's machine with yardr settings set shell_cards true"
	const turnOff = "Turn it off in footplate's settings or on the yard's machine with yardr settings set shell_cards false"

	// A yard that is not hosted, behind a gateway all the same.
	z := newApproveYard(t, false)
	jo := z.token("jo@example.net")
	reads := func() string {
		t.Helper()
		s, err := z.st.Settings(ctx)
		must(t, err)
		return s[store.ShellCardsSetting]
	}
	head, err := z.st.Head(ctx)
	must(t, err)
	r := z.getNoFollow("/config", jo)
	row := shellCardsRow(r.body)
	for _, want := range []string{`<p class="wv-setting__name">Shell cards</p>`, shellCardsSentence, `<span class="wv-state">off</span>`, turnOn} {
		if !strings.Contains(row, want) {
			t.Errorf("GET /config of a yard that is not hosted: the row lacks %q:\n%s", want, row)
		}
	}
	if strings.Contains(row, "<form") || strings.Contains(row, "<button") || strings.Contains(row, "fresh sign-in") {
		t.Errorf("GET /config of a yard that is not hosted draws a control:\n%s", row)
	}
	if got := shellCardsJSON(t, z.getNoFollow("/config", jo, "Accept", "application/json").body); got == nil || got.Switch != "off" || got.Elsewhere != turnOn {
		t.Errorf("the JSON of /config of a yard that is not hosted tells the switch %+v, want off, elsewhere %q", got, turnOn)
	}
	// A POST to turn it on, under a sign-in that is fresh, and one to turn
	// it off: neither writes, and each says where.
	for _, c := range []struct{ action, token, say string }{
		{"on", jo, turnOn}, {"on", z.token("jo@example.net", authAt(time.Now().Add(5*time.Second))), turnOn}, {"off", jo, turnOff},
	} {
		if r := z.post(post, c.token, url.Values{"action": {c.action}}); r.status != http.StatusOK || !strings.Contains(html.UnescapeString(r.body), c.say) || reads() != "" {
			t.Errorf("turning it %s on a yard that is not hosted: %d, the switch reads %q:\n%s", c.action, r.status, reads(), r.body)
		}
	}
	// Turned on at the yard's machine, the row says it stands on and names
	// where it is turned off, and still draws no control.
	must(t, z.st.SetSetting(ctx, store.ShellCardsSetting, "true", "jo"))
	row = shellCardsRow(z.getNoFollow("/config", jo).body)
	if !strings.Contains(row, `<span class="wv-state wv-state--on">on</span>`) || !strings.Contains(row, turnOff) || strings.Contains(row, "<form") {
		t.Errorf("GET /config of a yard that is not hosted, with it on:\n%s", row)
	}
	if r := z.post(post, jo, url.Values{"action": {"off"}}); !strings.Contains(html.UnescapeString(r.body), turnOff) || reads() != "true" {
		t.Errorf("turning it off on a yard that is not hosted: %d, the switch reads %q:\n%s", r.status, reads(), r.body)
	}
	if evs, err := z.st.EventsSince(ctx, head, 1000); err != nil || len(evs) != 1 || evs[0].Kind != "setting_changed" {
		t.Errorf("the page wrote %+v (%v) beyond the one setting the test made", evs, err)
	}

	// A hosted yard whose view has no gateway to prove a sign-in is no better
	// placed to turn it on, and says the same.
	f := telemetryFixture(t, "jo")
	must(t, f.st.SetSetting(ctx, store.HostedSetting, "true", "jo"))
	if row := shellCardsRow(f.get("/config").body); !strings.Contains(row, turnOn) || strings.Contains(row, "<form") {
		t.Errorf("GET /config of a hosted yard with no gateway:\n%s", row)
	}
	if r := f.postForm(post, url.Values{"action": {"on"}}, "Origin", f.ts.URL); r.status != http.StatusOK || !strings.Contains(html.UnescapeString(r.body), turnOn) {
		t.Errorf("turning it on at a hosted yard with no gateway: %d:\n%s", r.status, r.body)
	}
	if s, err := f.st.Settings(ctx); err != nil || s[store.ShellCardsSetting] != "" {
		t.Errorf("a view with no gateway set the switch to %q (%v)", s[store.ShellCardsSetting], err)
	}
}
