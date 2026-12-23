package storetest

import (
	"context"
	"testing"

	"yardr.dev/yardr/internal/store"
)

// GiveGroupEnv puts g, which has no env_file, in a fresh store, has the
// operator give value for the variable name on the group's secret card, and
// answers the group as the store has it then: what a runner starts the
// group's next session from.
func GiveGroupEnv(t testing.TB, g store.Group, name, value string) store.Group {
	t.Helper()
	ctx, st := context.Background(), New(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := st.AddUser(ctx, "ada", "ada")
	must(err)
	must(st.SetSetting(ctx, store.OperatorSetting, "ada", "ada"))
	must(st.PutGroup(ctx, g, "ada"))
	b, err := st.CreateBead(ctx, store.NewBead{Title: "the work"}, "ada")
	must(err)
	ask, err := st.AddAsk(ctx, b.ID, store.Ask{Question: "The token", To: "ada", Context: []string{"The work needs it."},
		Secret: &store.AskSecret{Group: g.Name, Env: []string{name}}}, "yardmaster")
	must(err)
	_, err = st.GiveSecret(ctx, b.ID, ask, map[string]string{name: value}, "ada", true)
	must(err)
	given, err := st.GetGroup(ctx, g.Name)
	must(err)
	return *given
}
