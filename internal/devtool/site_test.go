package main

import (
	"regexp"
	"testing"
)

// goImportMeta is the tag that makes the vanity module path groundfog.dev
// resolve (#1298, #1302). `go get groundfog.dev/<pkg>` fetches
// https://groundfog.dev/<pkg>?go-get=1, which a static host answers with
// the root page or, for any other path, the 404 page: both must carry it.
var goImportMeta = regexp.MustCompile(`<meta\s+name="go-import"\s+content="groundfog\.dev git https://github\.com/groundfog-dev/groundfog"\s*/?>`)

// TestSiteServesGoImport: the site's root page and 404 page both carry the
// go-import tag, so go get resolves groundfog.dev for the module root and
// for every package under it (#1316).
func TestSiteServesGoImport(t *testing.T) {
	for _, page := range []string{"site/index.html", "site/404.html"} {
		if !goImportMeta.MatchString(readRepoFile(t, page)) {
			t.Errorf("%s: no go-import meta tag for groundfog.dev", page)
		}
	}
}
