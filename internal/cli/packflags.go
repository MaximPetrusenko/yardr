package cli

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"yardr.dev/yardr/internal/pack"
	"yardr.dev/yardr/internal/store"
)

// registerNumbers registers the depot's own numbers for stages of the
// line's flows, which its import record keeps beside the line's: a stored
// flow is shared by every depot that points at it.
func (f *packFlags) registerNumbers(c *cobra.Command) {
	c.Flags().StringArrayVar(&f.max, "max", nil, "<stage>=N: this depot's own cap on its beads in the stage at once, read before the line's; 0 takes it away (repeatable; default: as at the last import)")
	c.Flags().StringArrayVar(&f.pace, "pace", nil, "<stage>="+store.PaceOff+": this depot's beads in the stage do not wait for pace, whatever the line says; ="+pack.PaceOn+" takes that away (repeatable; default: as at the last import)")
}

// parseMaps reads the import's <name>=<value> flags into its options: the
// crew members and groups the yard's take the line's as, and the depot's
// own numbers by stage.
func (f *packFlags) parseMaps() error {
	f.opts.Crew = map[string]string{}
	for _, kv := range f.crew {
		from, to, ok := strings.Cut(kv, "=")
		if !ok || from == "" || to == "" {
			return fmt.Errorf("--crew %q: want <line's name>=<yard's crew member>", kv)
		}
		f.opts.Crew[from] = to
	}
	f.opts.Groups = map[string]string{}
	for _, kv := range f.groups {
		from, to, ok := strings.Cut(kv, "=")
		if !ok || from == "" || to == "" {
			return fmt.Errorf("--group %q: want <line's group>=<yard's group>", kv)
		}
		f.opts.Groups[from] = to
	}
	f.opts.Max = map[string]int{}
	for _, kv := range f.max {
		stage, v, ok := strings.Cut(kv, "=")
		n, err := strconv.Atoi(v)
		if !ok || stage == "" || err != nil {
			return fmt.Errorf("--max %q: want <stage>=<number of beads>", kv)
		}
		f.opts.Max[stage] = n
	}
	f.opts.Pace = map[string]string{}
	for _, kv := range f.pace {
		stage, v, ok := strings.Cut(kv, "=")
		if !ok || stage == "" || v == "" {
			return fmt.Errorf("--pace %q: want <stage>=%s or <stage>=%s", kv, store.PaceOff, pack.PaceOn)
		}
		f.opts.Pace[stage] = v
	}
	return nil
}
