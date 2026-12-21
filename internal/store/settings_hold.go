package store

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// HoldSetting is the machine's floor, asked before every start that runs something here (Help says more); unset, nothing is held.
const HoldSetting = "hold"

var holdSetting = Setting{Key: HoldSetting, Help: "the machine's floor: a condition on the machine's windows, in the grammar of a route's, such as machine.mem<90,machine.pressure<50, read before every start that runs an agent or a script here, whatever its route says and whatever the bead's priority; a start waits while a comparison fails. machine.load alone may pass 100, as machine.load<400, the load being a percent of the cores; unset, nothing is held", Check: func(v string) error { _, err := parseHold(v); return err }}

// parseHold reads the hold as ParseQuota reads a route's condition, so what a route refuses it refuses, but for two things. Each comparison names a window of the machine: a bare label would mean a provider's window, which a yard-wide hold has no group to read, and would never fail. And machine.load may pass 100, which a route's number may not: the load reads past it on a busy machine.
func parseHold(when string) ([]QuotaLimit, error) {
	var out []QuotaLimit
	for _, part := range strings.Split(when, ",") {
		ls, err := ParseQuota(part)
		label, num, _ := strings.Cut(part, "<")
		if n, nerr := strconv.ParseFloat(strings.TrimSpace(num), 64); err != nil && nerr == nil && strings.TrimSpace(label) == "machine.load" && n > 100 && n < 1e6 {
			ls, err = []QuotaLimit{{Source: "machine", Label: "load", Under: n}}, nil
		}
		if err == nil && ls[0].Source != "machine" {
			err = fmt.Errorf("%q is not a window of the machine, as machine.mem<90", part)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", HoldSetting, err)
		}
		out = append(out, ls...)
	}
	return out, nil
}

// HoldFails is why the hold keeps a start from going: the comparisons that failed, as a group passed over named for the setting. A value that does not parse, which SetSetting never writes, holds nothing.
func HoldFails(now time.Time, hold string, quota func(source string) Quota) (PassedGroup, bool) {
	limits, _ := parseHold(hold)
	failed, _, _, resets, machine := judge(now, limits, quota, "", "the hold")
	return PassedGroup{Group: HoldSetting, Reason: strings.Join(failed, "; "), Machine: machine, ResetsAt: resets}, len(failed) > 0
}
