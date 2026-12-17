package store

import (
	"fmt"
	"strings"
	"unicode"
)

func checkRouteName(name string, routes []Route, except string) error {
	if name == "" {
		return nil
	}
	for _, r := range routes {
		if r.ID != except && strings.EqualFold(name, r.ID) {
			return fmt.Errorf("route name %q: a route name cannot equal route id %s", name, r.ID)
		}
	}
	runes := []rune(name)
	if len(runes) == 0 || len(runes) > 40 {
		return fmt.Errorf("route name %q: use 1 to 40 characters", name)
	}
	if !unicode.IsLetter(runes[0]) {
		return fmt.Errorf("route name %q: start with a letter", name)
	}
	if strings.TrimSpace(name) != name || strings.Contains(name, "  ") {
		return fmt.Errorf("route name %q: no leading, trailing or double spaces", name)
	}
	for _, r := range runes {
		if r != '-' && r != ' ' && !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return fmt.Errorf("route name %q: use letters, digits, spaces and hyphens", name)
		}
	}
	for _, r := range routes {
		if r.ID != except && r.Name != "" && strings.EqualFold(name, r.Name) {
			return fmt.Errorf("route name %q: a route is already named %s", name, r.Name)
		}
	}
	return nil
}
