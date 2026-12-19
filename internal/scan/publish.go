package scan

import (
	"github.com/rainhuang0220/whereToken/internal/adapter/codex"
	"slices"
)

// PublicationBlocked applies equally to the private batch, public projection
// and optional community board. The local report remains readable.
func (r Result) PublicationBlocked() bool {
	return r.Failure != "" || slices.Contains(r.Errors, codex.MixedWarning)
}
