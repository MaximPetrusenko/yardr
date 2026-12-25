package rpc

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// A refused call on a card leaves one line in the yard's log: the method, the
// ask and a reason of the fixed list, and nothing the card or the call says.
func TestARefusedCallOnACardIsLoggedByItsReason(t *testing.T) {
	ctx := context.Background()
	y := newRunYard(t)
	// lines posts the call, which the yard is to refuse, and answers how many
	// lines the log has of a refused card, with the log.
	lines := func(method, from, body string) (int, string) {
		t.Helper()
		y.log.Reset()
		if w := y.post(method, from, y.jo, strings.NewReader(body)); !strings.Contains(w.Body.String(), `"error"`) {
			t.Fatalf("%s %s is answered %s, want a refusal", method, body, w.Body)
		}
		got := y.log.String()
		// The card's words and the value given.
		for _, held := range []string{"calls_per_hour", "kim", "hunter2"} {
			if strings.Contains(got, held) {
				t.Errorf("%s %s: the log tells %q: %s", method, body, held, got)
			}
		}
		return strings.Count(got, "a device's call on a card was refused"), got
	}
	refused := func(method, from, body, want string) {
		t.Helper()
		if n, got := lines(method, from, body); n != 1 || !strings.Contains(got, want) {
			t.Errorf("%s %s: the log holds %q, want one line with %q", method, body, got, want)
		}
	}
	notLogged := func(method, from, body string) {
		t.Helper()
		if n, got := lines(method, from, body); n != 0 {
			t.Errorf("%s %s answers no card, and the log holds %q", method, body, got)
		}
	}
	kim := y.strongAsk(t, "jo", "kim")
	given := y.secretYard.args(map[string]string{"CRM_TOKEN": "hunter2"})

	refused("ApproveAsk", onTheMachine, fmt.Sprintf(`{"bead":"yd-crm","ask":%d}`, kim),
		fmt.Sprintf("method=ApproveAsk ask=%d reason=unweighed", kim))
	refused("GiveSecret", onTheMachine, fmt.Sprintf(`{"bead":"yd-crm","ask":%d,"values":{"hunter2":"hunter2"}}`, y.ask),
		fmt.Sprintf("method=GiveSecret ask=%d reason=other", y.ask))
	// A card's action names its ask in the card's id.
	refused("ActCard", onTheMachine, fmt.Sprintf(`{"req":{"id":"ask:yd-crm:%d","action":"decline","turn":3,"words":"no"}}`, kim),
		fmt.Sprintf("method=ActCard ask=%d reason=stale", kim))
	// A preview's id is no ask's, though its app is named in digits.
	notLogged("ActCard", onTheMachine, `{"req":{"id":"preview:123","action":"approve_preview","revision":"r"}}`)
	// Only ActCard takes an ask from req.id; an unrelated call may carry
	// unknown fields without naming an ask.
	notLogged("GetCard", onTheMachine, fmt.Sprintf(`{"req":{"id":"ask:yd-crm:%d"}}`, kim))

	// In the clear, judged once the body is read and before it: a giving down
	// the link with no sealing, then calls from another machine, of which only
	// the answer to a card is logged, with no ask read.
	refused("GiveSecret", linkRemoteAddr, given, fmt.Sprintf(`method=GiveSecret ask=%d reason="in the clear"`, y.ask))
	refused("ApproveAsk", elsewhere, y.args(), `method=ApproveAsk reason="in the clear"`)
	notLogged("Groups", elsewhere, `{}`)

	if _, err := y.st.PutSource(ctx, "crm.yaml", strings.Replace(secretDecl, "\n", "\n# moved\n", 1), "jo"); err != nil {
		t.Fatal(err)
	}
	refused("ApproveAsk", onTheMachine, y.args(), fmt.Sprintf("method=ApproveAsk ask=%d reason=stale", y.run))
	if err := y.st.DeclineAsk(ctx, "yd-crm", kim, "no", "jo"); err != nil {
		t.Fatal(err)
	}
	refused("ApproveAsk", onTheMachine, strongArgs(kim), fmt.Sprintf("method=ApproveAsk ask=%d reason=not_open", kim))

	// A pick on a question that is asked no more, and a giving to a card from
	// before its source was replaced.
	color, err := y.st.AddAsk(ctx, "yd-crm", store.Ask{Question: "Which color?", To: "jo", Context: []string{"The button has none."},
		Options: []store.AskOption{{Label: "Red", Consequence: "the button is red"}, {Label: "Blue", Consequence: "the button is blue"}}}, "yardmaster")
	if err != nil {
		t.Fatal(err)
	}
	if err := y.st.TakeBackAsk(ctx, "yd-crm", color, "settled", "yardmaster"); err != nil {
		t.Fatal(err)
	}
	refused("AnswerAsk", onTheMachine, fmt.Sprintf(`{"bead":"yd-crm","ask":%d,"option":1}`, color), fmt.Sprintf("method=AnswerAsk ask=%d reason=not_open", color))
	d := regexp.MustCompile(`https://[a-z.]+`).ReplaceAllString(secretDecl, "https://other.example.com")
	if _, err := y.st.PutSource(ctx, "crm.yaml", d, "jo"); err != nil {
		t.Fatal(err)
	}
	refused("GiveSecret", onTheMachine, given, fmt.Sprintf("method=GiveSecret ask=%d reason=stale", y.ask))
}
