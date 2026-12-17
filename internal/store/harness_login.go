package store

import "yardr.dev/yardr/internal/source"

type LoginRecipe = source.LoginRecipe
type LoginMethod = source.LoginMethod
type Verified = source.Verified

// JournalLoginAskKey is the providers journal's metadata key of the mark of
// a sign-in of kind asked for from Providers, which no crew session carries:
// one key per kind, since a bead's metadata is merged by key.
func JournalLoginAskKey(kind string) string { return HarnessLoginAskKey + ":" + kind }

// LogoutSource is the harness's own sign-out, which harness logout runs
// (runask_provider.go): its arguments, which must ask nothing, and the --help
// they were read from in an empty home, logging nothing out.
type LogoutSource struct {
	Verified Verified `yaml:"verified" json:"verified"`
	Argv     []string `yaml:"argv" json:"argv"`
}
