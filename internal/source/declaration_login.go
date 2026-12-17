package source

import (
	"strings"

	"go.yaml.in/yaml/v3"
)

// A connector brings one login program. Its arguments name services that
// share a login, so there is no choice of method to add flags to them.
func (r *reader) loginRecipe(e entry) *LoginRecipe {
	var recipe LoginRecipe
	before := len(r.errs)
	for _, f := range r.entries(e.v, e.path, "verified", "argv", "open_url", "code", "input", "result") {
		switch f.key {
		case "verified":
			for _, v := range r.entries(f.v, f.path, "from", "on") {
				switch v.key {
				case "from":
					recipe.Verified.From, _ = r.str(v.v, v.path)
				case "on":
					if v.v.Kind == yaml.ScalarNode && v.v.Tag == "!!timestamp" {
						recipe.Verified.On = v.v.Value
					} else {
						recipe.Verified.On, _ = r.str(v.v, v.path)
					}
				}
			}
		case "argv":
			recipe.Argv = r.command(f, "service")
			if len(recipe.Argv) > 0 && strings.HasPrefix(recipe.Argv[0], "/") {
				r.errf(f.v, f.path, "the program %q is absolute: a login program is a file beside the declaration that the yard copies and hashes", recipe.Argv[0])
			}
		case "open_url":
			recipe.OpenURL, _ = r.str(f.v, f.path)
		case "code":
			recipe.Code, _ = r.str(f.v, f.path)
		case "input":
			recipe.Input, _ = r.str(f.v, f.path)
		case "result":
			recipe.Result, _ = r.str(f.v, f.path)
		}
	}
	if len(r.errs) == before {
		switch {
		case len(recipe.Argv) == 0:
			r.errf(e.v, join(e.path, "argv"), "missing: the login program and its services")
		case recipe.Result == "":
			r.errf(e.v, join(e.path, "result"), "missing: the pattern naming the account")
		default:
			if err := recipe.Check(); err != nil {
				r.errf(e.v, e.path, "%v", err)
			}
		}
	}
	return &recipe
}
