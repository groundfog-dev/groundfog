package main

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"errors"
	"html"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// goImportMeta is the tag that makes the vanity module path groundfog.dev
// resolve (#1298, #1302). `go get groundfog.dev/<pkg>` fetches
// https://groundfog.dev/<pkg>?go-get=1, which a static host answers with
// the root page or, for any other path, the 404 page: both must carry it.
var goImportMeta = regexp.MustCompile(`<meta\s+name="go-import"\s+content="groundfog\.dev git https://github\.com/groundfog-dev/groundfog"\s*/?>`)

// goImportHead is how site/astro.config.mjs declares the tag, in the head
// of every page Starlight builds, the 404 page included.
var goImportHead = regexp.MustCompile(`(?s)tag: 'meta',\s*attrs: \{\s*name: 'go-import',\s*content: 'groundfog\.dev git https://github\.com/groundfog-dev/groundfog',\s*\}`)

// TestSiteServesGoImport: the site's root page and 404 page both carry the
// go-import tag, so go get resolves groundfog.dev for the module root and
// for every package under it (#1316). The site is built (#1326), so the
// config must put the tag in every page's head, and a build in site/dist,
// when there is one, must have it on both pages; the site workflow's verify
// job checks what is deployed.
func TestSiteServesGoImport(t *testing.T) {
	config := readRepoFile(t, "site/astro.config.mjs")
	if !goImportHead.MatchString(config) {
		t.Fatal("site/astro.config.mjs: no go-import meta tag for groundfog.dev")
	}
	if !regexp.MustCompile(`head: \[\s*goImport,`).MatchString(config) {
		t.Error("site/astro.config.mjs: the go-import tag is not in Starlight's head")
	}
	for _, page := range []string{"site/dist/index.html", "site/dist/404.html"} {
		b, err := os.ReadFile("../../" + page)
		if errors.Is(err, fs.ErrNotExist) {
			continue // not built
		}
		if err != nil {
			t.Fatal(err)
		}
		if !goImportMeta.Match(b) {
			t.Errorf("%s: no go-import meta tag for groundfog.dev", page)
		}
	}
}

// readSitePage returns a page of the built site, site/dist, or skips the
// test when the site isn't built; CI's site job builds it first.
func readSitePage(t *testing.T, page string) string {
	t.Helper()
	b, err := os.ReadFile("../../site/dist/" + page)
	if errors.Is(err, fs.ErrNotExist) {
		t.Skip("site/dist is not built: run just site")
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	jsonLD    = regexp.MustCompile(`(?s)<script type="application/ld\+json">(.*?)</script>`)
	tags      = regexp.MustCompile(`(?s)<[^>]*>`)
	scripts   = regexp.MustCompile(`(?is)<script\b.*?</script>|<style\b.*?</style>`)
	heading   = regexp.MustCompile(`(?s)<h[23][^>]*>(.*?)</h[23]>`)
	spaces    = regexp.MustCompile(`\s+`)
	ogImage   = regexp.MustCompile(`<meta property="og:image" content="https://groundfog\.dev(/og/[^"]+\.png)"\s*/?>`)
	pageTitle = regexp.MustCompile(`(?s)<title[^>]*>(.*?)</title>`)
	metaDesc  = regexp.MustCompile(`<meta name="description" content="([^"]*)"\s*/?>`)
	canonical = regexp.MustCompile(`<link rel="canonical" href="([^"]*)"\s*/?>`)
	twImage   = regexp.MustCompile(`<meta name="twitter:image" content="https://groundfog\.dev(/og/[^"]+\.png)"\s*/?>`)
)

// visibleText is an HTML fragment's text as a reader sees it, with
// typographic quotes, which the Markdown renderer puts in, made plain.
func visibleText(s string) string {
	s = scripts.ReplaceAllString(s, " ")
	s = html.UnescapeString(tags.ReplaceAllString(s, " "))
	s = strings.NewReplacer("’", "'", "‘", "'", "“", `"`, "”", `"`).Replace(s)
	return strings.TrimSpace(spaces.ReplaceAllString(s, " "))
}

// structuredData returns the JSON-LD objects of a built page.
func structuredData(t *testing.T, page string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for _, m := range jsonLD.FindAllStringSubmatch(readSitePage(t, page), -1) {
		var v map[string]any
		if err := json.Unmarshal([]byte(m[1]), &v); err != nil {
			t.Fatalf("%s: JSON-LD is not valid JSON: %v", page, err)
		}
		out = append(out, v)
	}
	return out
}

// TestSiteStructuredData: the home page describes groundfog as a
// SoftwareApplication, and the comparison page's questions as a FAQPage
// (#1305 7, #1327), whose every question is a heading on the page and
// every answer its text, word for word, as search engines require.
func TestSiteStructuredData(t *testing.T) {
	home := structuredData(t, "index.html")
	if len(home) != 1 || home[0]["@type"] != "SoftwareApplication" {
		t.Fatalf("index.html: want one SoftwareApplication, got %v", home)
	}
	for k, want := range map[string]string{
		"name":                "groundfog",
		"applicationCategory": "DeveloperApplication",
		"operatingSystem":     "Linux, macOS, Windows",
		"license":             "https://www.apache.org/licenses/LICENSE-2.0",
	} {
		if home[0][k] != want {
			t.Errorf("index.html: SoftwareApplication %s = %v, want %q", k, home[0][k], want)
		}
	}
	if offer, _ := home[0]["offers"].(map[string]any); offer == nil || offer["price"] != "0" {
		t.Errorf("index.html: SoftwareApplication offers = %v, want a free Offer", home[0]["offers"])
	}

	const page = "alternatives/index.html"
	faq := structuredData(t, page)
	if len(faq) != 1 || faq[0]["@type"] != "FAQPage" {
		t.Fatalf("%s: want one FAQPage, got %v", page, faq)
	}
	text := visibleText(readSitePage(t, page))
	headings := map[string]bool{}
	for _, m := range heading.FindAllStringSubmatch(readSitePage(t, page), -1) {
		headings[visibleText(m[1])] = true
	}
	qs, _ := faq[0]["mainEntity"].([]any)
	if len(qs) == 0 {
		t.Fatalf("%s: FAQPage has no questions", page)
	}
	for _, q := range qs {
		q, _ := q.(map[string]any)
		name, _ := q["name"].(string)
		answer, _ := q["acceptedAnswer"].(map[string]any)
		body, _ := answer["text"].(string)
		if !headings[name] {
			t.Errorf("%s: the FAQ question %q is no heading on the page", page, name)
		}
		if body == "" || !strings.Contains(text, body) {
			t.Errorf("%s: the answer to %q isn't on the page word for word", page, name)
		}
	}
	for _, other := range []string{"404.html", "guides/products/pubsub/index.html"} {
		if got := structuredData(t, other); len(got) != 0 {
			t.Errorf("%s: unexpected structured data %v", other, got)
		}
	}
}

// TestSiteCanonical: every page names its own address as canonical, except
// the 404 page, which answers for every path without a file. The home
// page's og:type is website, where Starlight says article.
func TestSiteCanonical(t *testing.T) {
	readSitePage(t, "index.html")
	const dist = "../../site/dist"
	err := filepath.WalkDir(dist, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dist, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		var want, got string
		if rel != "404.html" {
			want = "https://groundfog.dev/" + strings.TrimSuffix(rel, "index.html")
		}
		if m := canonical.FindSubmatch(b); m != nil {
			got = string(m[1])
		}
		if got != want {
			t.Errorf("%s: canonical URL %q, want %q", path, got, want)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(readSitePage(t, "index.html"), `<meta property="og:type" content="website"`) {
		t.Error("index.html: og:type isn't website")
	}
}

// TestSiteSitemapDates: every page in the sitemap has the date it last
// changed (site/src/plugins/lastmod.mjs). The build leaves the dates out
// in a shallow clone, so a job that builds the site needs the full history.
func TestSiteSitemapDates(t *testing.T) {
	var sitemap struct {
		URLs []struct {
			Loc     string `xml:"loc"`
			LastMod string `xml:"lastmod"`
		} `xml:"url"`
	}
	if err := xml.Unmarshal([]byte(readSitePage(t, "sitemap-0.xml")), &sitemap); err != nil {
		t.Fatal(err)
	}
	if len(sitemap.URLs) == 0 {
		t.Fatal("sitemap-0.xml has no pages")
	}
	for _, u := range sitemap.URLs {
		if _, err := time.Parse(time.RFC3339, u.LastMod); err != nil {
			t.Errorf("%s: no lastmod date (is this a shallow clone, or the page not committed?): %v", u.Loc, err)
		}
	}
}

// TestSiteOpenGraphImages: every built page names an Open Graph and a
// Twitter image, generated at build time (site/src/og.ts, #1327), that is
// a 1200×630 PNG in site/dist.
func TestSiteOpenGraphImages(t *testing.T) {
	readSitePage(t, "index.html")
	var pages int
	err := filepath.WalkDir("../../site/dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		pages++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		og, tw := ogImage.FindSubmatch(b), twImage.FindSubmatch(b)
		if og == nil || tw == nil {
			t.Errorf("%s: no og:image or twitter:image on groundfog.dev", path)
			return nil
		}
		if !bytes.Equal(og[1], tw[1]) {
			t.Errorf("%s: og:image %s and twitter:image %s differ", path, og[1], tw[1])
		}
		f, err := os.Open("../../site/dist" + string(og[1]))
		if err != nil {
			t.Errorf("%s: %v", path, err)
			return nil
		}
		defer f.Close()
		c, err := png.DecodeConfig(f)
		if err != nil || c.Width != 1200 || c.Height != 630 {
			t.Errorf("%s: %s is not a 1200×630 PNG (%dx%d, %v)", path, og[1], c.Width, c.Height, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pages == 0 {
		t.Fatal("site/dist has no pages")
	}
}

// TestSiteBrandAssetsMatch: the favicons the site serves are copies of the
// brand assets in docs/brand/ (#1420), so a brand change reaches the site.
func TestSiteBrandAssetsMatch(t *testing.T) {
	for site, brand := range map[string]string{
		"site/public/favicon.ico": "docs/brand/favicon.ico",
		"site/public/favicon.svg": "docs/brand/logo-tile.svg",
	} {
		if !bytes.Equal([]byte(readRepoFile(t, site)), []byte(readRepoFile(t, brand))) {
			t.Errorf("%s differs from %s: copy it again", site, brand)
		}
	}
}

// TestSiteToolsMatchConsole: the site and the Web console need the same
// Node.js and pnpm, so `just doctor`, which reads the console's pins,
// checks the site's recipes too.
func TestSiteToolsMatchConsole(t *testing.T) {
	type pkg struct {
		PackageManager string            `json:"packageManager"`
		Engines        map[string]string `json:"engines"`
	}
	var site, console pkg
	for file, p := range map[string]*pkg{"site/package.json": &site, "console/package.json": &console} {
		if err := json.Unmarshal([]byte(readRepoFile(t, file)), p); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
	}
	if site.PackageManager != console.PackageManager {
		t.Errorf("site/package.json pins %q, console/package.json %q", site.PackageManager, console.PackageManager)
	}
	if site.Engines["node"] != console.Engines["node"] {
		t.Errorf("site/package.json needs node %q, console/package.json %q", site.Engines["node"], console.Engines["node"])
	}
	if strings.TrimSpace(readRepoFile(t, "site/.nvmrc")) != strings.TrimSpace(readRepoFile(t, "console/.nvmrc")) {
		t.Error("site/.nvmrc differs from console/.nvmrc")
	}
}

// TestSiteMetaDescriptions: every built page has a meta description of 25
// to 160 characters, the range search engines ask for; Bing reports pages
// outside it. A release page's is the first sentence of its notes
// (site/src/releases.ts).
func TestSiteMetaDescriptions(t *testing.T) {
	readSitePage(t, "index.html")
	var pages int
	err := filepath.WalkDir("../../site/dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		pages++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		m := metaDesc.FindSubmatch(b)
		if m == nil {
			t.Errorf("%s: no meta description", path)
			return nil
		}
		desc := html.UnescapeString(string(m[1]))
		if n := utf8.RuneCountInString(desc); n < 25 || n > 160 {
			t.Errorf("%s: the meta description has %d characters, want 25 to 160: %q", path, n, desc)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pages == 0 {
		t.Fatal("site/dist has no pages")
	}
}

// TestSiteTitles: every built page has a <title> of at most 70 characters;
// Bing reports longer ones, and no two pages share one. Starlight's " | groundfog" suffix counts. Only
// the first <title> is the page's: an inline SVG may have its own.
func TestSiteTitles(t *testing.T) {
	readSitePage(t, "index.html")
	var pages int
	titles := map[string]string{}
	err := filepath.WalkDir("../../site/dist", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".html") {
			return err
		}
		pages++
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		m := pageTitle.FindSubmatch(b)
		if m == nil {
			t.Errorf("%s: no title", path)
			return nil
		}
		text := strings.TrimSpace(html.UnescapeString(string(m[1])))
		if n := utf8.RuneCountInString(text); n == 0 || n > 70 {
			t.Errorf("%s: the title has %d characters, want 1 to 70: %q", path, n, text)
		}
		if other, ok := titles[text]; ok {
			t.Errorf("%s: the same title as %s: %q", path, other, text)
		}
		titles[text] = path
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if pages == 0 {
		t.Fatal("site/dist has no pages")
	}
}
