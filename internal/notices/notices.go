// Package notices embeds groundfog's licence and its Third-party notices
// (ADR 0105), which `groundfog licences` prints.
//
// dist/THIRD-PARTY-NOTICES.txt is written by `just notices`, which `just
// release` runs, and is never committed, so plain `go build` works without
// it, as it does without the Web console's bundle (ADR 0060).
package notices

import (
	"embed"
	"io/fs"
)

// Licence is groundfog's own licence, a copy of the repository's LICENSE.
//
//go:embed LICENSE
var Licence string

//go:embed all:dist
var dist embed.FS

// ThirdParty is the Third-party notices, or "" in a build without them.
var ThirdParty = read(dist)

func read(fsys fs.FS) string {
	b, err := fs.ReadFile(fsys, "dist/THIRD-PARTY-NOTICES.txt")
	if err != nil {
		return "" // not generated: nothing else fails an embedded read
	}
	return string(b)
}
