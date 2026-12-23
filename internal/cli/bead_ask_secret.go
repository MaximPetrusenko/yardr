// The secret flags of bead ask: what --secret-group does not go with, and
// how an ask for a secret is told once it is filed.
package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/agents"
	"yardr.dev/yardr/internal/store"
)

// checkGroupSecretFlags holds --secret-group to its --env and to no flag of
// another card or of another kind of secret. The names themselves are the
// yard's to judge.
func checkGroupSecretFlags(c *cobra.Command) error {
	if !c.Flags().Changed("secret-group") {
		return nil
	}
	for _, other := range []string{"secret", "secret-login", "secret-hook", "source", "for-user", "for-crew", "as",
		"run", "run-word", "run-shell", "run-dir", "depot-push", "depot-push-off"} {
		if c.Flags().Changed(other) {
			return fmt.Errorf("--secret-group asks for values of a group's environment, and goes with --env alone: not with --%s", other)
		}
	}
	if group, _ := c.Flags().GetString("secret-group"); strings.TrimSpace(group) == "" {
		return fmt.Errorf("--secret-group names no group: yardr group list has the yard's")
	}
	if !c.Flags().Changed("env") {
		return fmt.Errorf("--secret-group needs --env NAME,NAME: the variables each session of the group is to have")
	}
	return nil
}

// askedForSecret is what the filed ask for secret asks for, in a line.
func askedForSecret(secret *store.AskSecret) string {
	switch {
	case secret.Group != "":
		return fmt.Sprintf("%s, for the group %s", secret.Names(), secret.Group)
	case secret.Hook != "":
		return fmt.Sprintf("the signing secret for the hook %s (POST /hooks/%s)", secret.Hook, secret.Hook)
	case secret.Login != "":
		whose := "the"
		if secret.As != "" {
			whose = secret.As + "'s"
		}
		return fmt.Sprintf("%s for %s waiting login %s", secret.Names(), whose, secret.Login)
	case secret.User != "":
		return fmt.Sprintf("%s, %s's own address in the source %s", secret.Names(), secret.User, secret.Source)
	case secret.Harness != "":
		label := secret.Harness
		if h, ok := agents.Lookup(secret.Harness); ok && h.Label != "" {
			label = h.Label
		}
		return fmt.Sprintf("%s, the API key %s runs with on the operator's login, %s", secret.Names(), label, secret.KeyAskedFor())
	case secret.Crew != "":
		return fmt.Sprintf("%s, for crew member %s in the source %s", secret.Names(), secret.Crew, secret.Source)
	case secret.As != "":
		return fmt.Sprintf("%s of the source %s, as %s", secret.Names(), secret.Source, secret.As)
	}
	return fmt.Sprintf("%s of the source %s", secret.Names(), secret.Source)
}
