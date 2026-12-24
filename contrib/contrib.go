// Package contrib carries the scripts of this directory that the packs bring
// too, so that each is one file: it stays beside its tests, where the docs
// have an operator install it from and `yardr upgrade` reads it, and package
// packs shows it in every pack that names it. go:embed cannot reach out of the
// package naming the pattern, and packs cannot import contrib/assembly, whose
// tests read packs.
package contrib

import "embed"

// FS holds those scripts by their path under contrib/.
//
//go:embed assembly/merge-local assembly/post-review assembly/pr-ci assembly/push-fix deploy/deploy-void
var FS embed.FS
