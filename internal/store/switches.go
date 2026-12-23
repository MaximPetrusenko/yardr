package store

import (
	"context"
	"fmt"
)

// Switch is a setting SetSwitch turns: its value for on and for off, whether unset reads as on, and whether on is weighty (code).
type Switch struct {
	Values         map[bool]string
	Unset, Weighty bool
}

// Switches are the switches by their setting's key; each is told to an operator's devices alone (DeviceTold).
var Switches = map[string]Switch{
	ShellCardsSetting:   {Values: map[bool]string{true: "true", false: "false"}, Weighty: true},
	GeneralCardsSetting: {Values: map[bool]string{true: "true", false: "false"}, Unset: true, Weighty: true},
	AutoUpgradeSetting:  {Values: map[bool]string{true: "notify", false: "off"}},
}

// On reports whether the switch is on where its setting reads value, "" where it is unset.
func (sw Switch) On(value string) bool { return or(value, sw.Values[sw.Unset]) == sw.Values[true] }

// SwitchChange is what SetSwitch answers: the switch, and whether it was on before and is on now.
type SwitchChange struct {
	Key string `json:"key"`
	Was bool   `json:"was"`
	Is  bool   `json:"is"`
}

// SetSwitch turns a switch on or off from a paired device of the operator, through setSetting's ActChangeSetting gate and marked with
// the device (writeVia). On of a weighty one lets a command run as typed, so without weighed it is refused before anything is written.
func (s *Store) SetSwitch(ctx context.Context, key string, on bool, actor string, weighed bool) (*SwitchChange, error) {
	sw, ok := Switches[key]
	if !ok {
		return nil, fmt.Errorf("no switch %q; there is: %s, %s, %s", key, ShellCardsSetting, GeneralCardsSetting, AutoUpgradeSetting)
	}
	if err := weighedWriteRefusal("turning "+key+" on", weighed || !on || !sw.Weighty); err != nil {
		return nil, err
	}
	out := &SwitchChange{Key: key, Is: on}
	err := s.writeVia(ctx, func(w *wtx) error {
		out.Was = sw.On(w.settingValue(key))
		return w.setSetting(ctx, key, sw.Values[on], true, actor, nil)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// TellSwitches fills told, an operator's device's settings, with general_cards and auto_upgrade as they read where unset: a device
// told neither knows its yard has no such switch.
func TellSwitches(told map[string]string) {
	for _, key := range []string{GeneralCardsSetting, AutoUpgradeSetting} {
		told[key] = or(told[key], Switches[key].Values[Switches[key].Unset])
	}
}
