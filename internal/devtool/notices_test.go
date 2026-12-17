package main

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// npmNotices renders the notices of a console whose node_modules holds
// files and whose bundle includes bundled, with the committed copies.
func npmNotices(t *testing.T, files map[string]string, bundled []string, copies map[string]licenceCopy) (string, error) {
	t.Helper()
	list, err := json.Marshal(bundled)
	if err != nil {
		t.Fatal(err)
	}
	files[bundledFilesName] = string(list)
	pkgs, err := npmPackages(writeFixture(t, files))
	if err != nil {
		return "", err
	}
	return renderNotices("groundfog", pkgs, copies, true)
}

func wantAll(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("no %q in:\n%s", w, got)
		}
	}
}

func wantError(t *testing.T, err error, want ...string) {
	t.Helper()
	if err == nil {
		t.Fatalf("no error, want one with %q", want)
	}
	wantAll(t, err.Error(), want...)
}

func TestNoticesGroupIdenticalTexts(t *testing.T) {
	files := map[string]string{
		"node_modules/b/package.json":         `{"name":"b","version":"2.0.0","license":"MIT","repository":"owner/b"}`,
		"node_modules/b/LICENSE":              "MIT text\r\nby X\r\n",
		"node_modules/b/index.js":             "",
		"node_modules/@s/a/package.json":      `{"name":"@s/a","version":"1.0.0","license":"MIT","repository":{"url":"git+https://github.com/s/a.git"}}`,
		"node_modules/@s/a/LICENSE.md":        "MIT text\nby X",
		"node_modules/@s/a/dist/index.js":     "",
		"node_modules/other/package.json":     `{"name":"other","version":"3.0.0","license":"ISC"}`,
		"node_modules/other/license":          "ISC text",
		"node_modules/other/license.js":       "code, not a licence",
		"node_modules/unshipped/LICENSE":      "unshipped text",
		"node_modules/unshipped/package.json": `{"name":"unshipped","version":"1.0.0","license":"MIT"}`,
	}
	bundled := []string{"node_modules/b/index.js", "node_modules/other/license.js", "node_modules/@s/a/dist/index.js"}
	got, err := npmNotices(t, files, bundled, nil)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(got, "MIT text\nby X"); n != 1 {
		t.Errorf("the shared text appears %d times, want 1:\n%s", n, got)
	}
	wantAll(t, got, "@s/a 1.0.0 (npm, MIT)\n    https://github.com/s/a\nb 2.0.0 (npm, MIT)\n    https://github.com/owner/b\n",
		"other 3.0.0 (npm, ISC)\n    https://www.npmjs.com/package/other/v/3.0.0\n", "ISC text")
	for _, no := range []string{"unshipped", "code, not a licence", "\r"} {
		if strings.Contains(got, no) {
			t.Errorf("%q in:\n%s", no, got)
		}
	}
	slices.Reverse(bundled)
	if again, err := npmNotices(t, files, bundled, nil); err != nil || again != got {
		t.Errorf("another order of the same files gave other notices (%v)", err)
	}
}

// A NOTICE file and the licence of a directory that shipped code is in are
// included; a licence of one it is not in isn't.
func TestNoticesNestedLicencesAndNoticeFiles(t *testing.T) {
	root := writeFixture(t, map[string]string{
		"LICENSE":                   "root licence",
		"NOTICE.txt":                "root notice",
		"internal/third/LICENSE":    "nested licence",
		"internal/third/sub/x.go":   "",
		"internal/unlinked/LICENSE": "unlinked licence",
		"internal/unlinked/y.go":    "",
		"notice.go":                 "package x",
	})
	p := &shippedPackage{kind: "Go module", name: "example.com/m", version: "v1.0.0", source: "https://example.com/m.zip", root: root}
	p.addFile(filepath.Join(root, "internal", "third", "sub", "x.go"))
	got, err := renderNotices("groundfog", []*shippedPackage{p}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, got, "example.com/m v1.0.0 (Go module)\n    https://example.com/m.zip\n", "root licence", "root notice",
		"example.com/m v1.0.0 (Go module), internal/third\n", "nested licence")
	if strings.Contains(got, "unlinked licence") || strings.Contains(got, "package x") {
		t.Errorf("included a file that is not a shipped package's licence:\n%s", got)
	}
}

// A licence that only a shipped file's header has is included, without the
// rest of its comment, unless the package's own licence says the same.
func TestNoticesSourceHeaders(t *testing.T) {
	const own = "Copyright 2009 Us\n\nRedistribution and use are\npermitted. NO WARRANTY.\n"
	root := writeFixture(t, map[string]string{
		"LICENSE": own,
		"m/exp.go": `// Copyright 2009 Us. Governed by the LICENSE file.

package m

// The original came with this notice.
//
// ====
// Copyright (C) 1993 by Them.
//
// Permission to use, copy, modify is granted, provided
// that this notice is preserved.
// ====
//
// exp(x) returns the exponential.
func exp() {}
`,
		"m/move.s":    "/*\n * Copyright Others\n *\n * Permission is hereby granted, free of charge.\n */\nTEXT move\n",
		"m/same.go":   "// Copyright 2009 Us\n//\n// Redistribution and use are permitted.\n// NO WARRANTY.\npackage m\n",
		"m/apache.go": "// Copyright 2020 Someone\n//\n// Licensed under the Apache License.\npackage m\n",
		"m/gone.go":   "// Copyright Unlinked\n// Permission is hereby granted.\npackage m\n",
	})
	p := &shippedPackage{kind: "Go module", name: "example.com/m", version: "v1.0.0", source: "https://example.com/m.zip", root: root}
	for _, f := range []string{"exp.go", "move.s", "same.go", "apache.go"} {
		p.addFile(filepath.Join(root, "m", f))
	}
	got, err := renderNotices("groundfog", []*shippedPackage{p}, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, got, "example.com/m v1.0.0 (Go module), in source files of m\n",
		"Copyright (C) 1993 by Them.\n\nPermission to use, copy, modify is granted, provided\nthat this notice is preserved.\n",
		"Copyright Others\n\nPermission is hereby granted, free of charge.\n")
	for _, no := range []string{"exponential", "original came", "Someone", "Unlinked", "/*", "*/"} {
		if strings.Contains(got, no) {
			t.Errorf("%q in:\n%s", no, got)
		}
	}
	if n := strings.Count(got, "Redistribution and use"); n != 1 {
		t.Errorf("the package's own licence appears %d times, want 1:\n%s", n, got)
	}
}

func TestNoticesMissingText(t *testing.T) {
	// A NOTICE, or a nested licence alone, is not the package's licence.
	files := map[string]string{
		"node_modules/bare/package.json":     `{"name":"bare","version":"1.2.3","license":"MIT"}`,
		"node_modules/bare/NOTICE":           "a notice",
		"node_modules/bare/vendor/x/LICENSE": "nested",
		"node_modules/bare/vendor/x/x.js":    "",
	}
	bundled := []string{"node_modules/bare/vendor/x/x.js"}
	key := "npm:bare"

	_, err := npmNotices(t, files, bundled, nil)
	wantError(t, err, "bare 1.2.3", "no licence text", key)

	got, err := npmNotices(t, files, bundled, map[string]licenceCopy{key: {Licence: "MIT", Source: "https://example.com/LICENSE", text: "copied text"}})
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, got, "Licence text from https://example.com/LICENSE", "copied text", "a notice", "nested")

	got, err = npmNotices(t, files, bundled, map[string]licenceCopy{key: {Licence: "MIT", Standard: true, text: "standard text"}})
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, got, "bare publishes no licence text; this is the standard MIT text", "standard text")

	_, err = npmNotices(t, files, bundled, map[string]licenceCopy{key: {Licence: "ISC", Source: "https://example.com/LICENSE", text: "copied text"}})
	wantError(t, err, "bare 1.2.3", "MIT", "ISC")

	_, err = npmNotices(t, files, bundled, map[string]licenceCopy{key: {Licence: "MIT", text: "copied text"}})
	wantError(t, err, key, "source")
}

// A Go module declares no licence, so a copy holds for one version of it.
func TestNoticesGoCopyNamesVersion(t *testing.T) {
	p := &shippedPackage{kind: "Go module", name: "example.com/m", version: "v1.1.0", source: "https://example.com/m.zip", root: t.TempDir()}
	c := licenceCopy{Licence: "MIT", Source: "https://example.com/LICENSE", text: "copied"}
	if _, err := renderNotices("groundfog", []*shippedPackage{p}, map[string]licenceCopy{"go:example.com/m@v1.1.0": c}, true); err != nil {
		t.Error(err)
	}
	_, err := renderNotices("groundfog", []*shippedPackage{p}, map[string]licenceCopy{"go:example.com/m@v1.0.0": c}, true)
	wantError(t, err, "no licence text", "go:example.com/m@v1.1.0", "remove")
}

func TestNoticesUnusedCopy(t *testing.T) {
	files := map[string]string{
		"node_modules/own/package.json": `{"name":"own","version":"1.0.0","license":"MIT"}`,
		"node_modules/own/LICENSE":      "its own",
		"node_modules/own/index.js":     "",
	}
	c := licenceCopy{Licence: "MIT", Source: "https://example.com/LICENSE", text: "copied"}
	_, err := npmNotices(t, files, []string{"node_modules/own/index.js"}, map[string]licenceCopy{"npm:own": c, "npm:gone": c})
	wantError(t, err, "npm:own", "npm:gone", "remove")
}

func TestReadLicenceIndex(t *testing.T) {
	index := `{"copies": {"npm:a": {"licence": "MIT", "source": "https://example.com/LICENSE", "file": "a.txt"}}, "addons": {"x.yaml": {"own": true}}}`
	ix, err := readLicenceIndex(writeFixture(t, map[string]string{"index.json": index, "a.txt": "MIT text"}))
	if err != nil {
		t.Fatal(err)
	}
	if c := ix.Copies["npm:a"]; c.text != "MIT text" || c.Licence != "MIT" || !ix.Addons["x.yaml"].Own {
		t.Errorf("read %+v", ix)
	}
	for name, files := range map[string]map[string]string{
		"no such text":  {"index.json": index},
		"empty text":    {"index.json": index, "a.txt": "\n"},
		"unknown field": {"index.json": `{"copies": {"npm:a": {"license": "MIT"}}}`},
	} {
		if _, err := readLicenceIndex(writeFixture(t, files)); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The bundler's list is what ships: a module of it that belongs to no
// package we know, or no list at all, must not pass silently.
func TestNPMPackagesUnreadable(t *testing.T) {
	_, err := npmNotices(t, map[string]string{}, []string{"\x00new-tool/helper.js"}, nil)
	wantError(t, err, "new-tool/helper.js")
	_, err = npmNotices(t, map[string]string{}, []string{}, nil)
	wantError(t, err, bundledFilesName)
	_, err = npmPackages(t.TempDir())
	wantError(t, err, "just console")
}

func TestRepositoryURL(t *testing.T) {
	for in, want := range map[string]string{
		`"git@github.com:o/r.git"`:                   "https://github.com/o/r",
		`"lukeed/clsx"`:                              "https://github.com/lukeed/clsx",
		`"github:o/r"`:                               "https://github.com/o/r",
		`{"url":"git://github.com/o/r.git"}`:         "https://github.com/o/r",
		`{"url":"git+ssh://git@github.com/o/r.git"}`: "https://github.com/o/r",
		`{"url":"https://github.com/o/r/"}`:          "https://github.com/o/r",
		`"gitlab:o/r"`:                               "",
		``:                                           "",
	} {
		if got := repositoryURL(json.RawMessage(in)); got != want {
			t.Errorf("repositoryURL(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestAddonPackages(t *testing.T) {
	dir := writeFixture(t, map[string]string{
		"theirs.yaml":       "# upstream v1.2.3\n",
		"theirs-v2.0.0.txt": "x",
		"ours.yaml":         "x",
	})
	theirs := addonOrigin{Name: "Theirs", Version: "v1.2.3", Source: "https://example.com/theirs", text: "their licence"}
	second := theirs
	second.Version = "v2.0.0"
	marked := map[string]addonOrigin{"theirs.yaml": theirs, "theirs-v2.0.0.txt": second, "ours.yaml": {Own: true}}
	pkgs, err := addonPackages(dir, marked)
	if err != nil {
		t.Fatal(err)
	}
	got, err := renderNotices("groundfog", pkgs, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, got, "Theirs v1.2.3 (embedded manifest)\n    https://example.com/theirs\n", "Theirs v2.0.0", "their licence")
	if strings.Contains(got, "ours") {
		t.Errorf("groundfog's own file is in the notices:\n%s", got)
	}

	for name, tt := range map[string]struct {
		file   string
		origin *addonOrigin
		want   string
	}{
		"unmarked":          {"ours.yaml", nil, "ours.yaml is marked neither"},
		"both":              {"ours.yaml", &addonOrigin{Own: true, Name: "Theirs"}, "ours.yaml"},
		"no source":         {"theirs.yaml", &addonOrigin{Name: "Theirs", Version: "v1.2.3", text: "x"}, "theirs.yaml"},
		"gone":              {"gone.yaml", &addonOrigin{Own: true}, "gone.yaml"},
		"version not in it": {"theirs.yaml", &second, "v2.0.0"},
	} {
		t.Run(name, func(t *testing.T) {
			m := map[string]addonOrigin{}
			for k, v := range marked {
				m[k] = v
			}
			delete(m, tt.file)
			if tt.origin != nil {
				m[tt.file] = *tt.origin
			}
			_, err := addonPackages(dir, m)
			wantError(t, err, tt.want)
		})
	}
}

// Every file GKE's add-ons embed is marked third-party or groundfog's own in
// the committed index (ADR 0105): no tool can tell where one came from.
func TestEmbeddedAddonsMarked(t *testing.T) {
	ix, err := readLicenceIndex("../../" + licencesDir)
	if err != nil {
		t.Fatal(err)
	}
	pkgs, err := addonPackages("../../"+addonsDir, ix.Addons)
	if err != nil {
		t.Fatal(err)
	}
	if len(pkgs) == 0 {
		t.Error("no embedded add-on is third-party")
	}
}

func TestCopiedPackages(t *testing.T) {
	root := writeFixture(t, map[string]string{"ui/button.tsx": "x"})
	c := copiedCode{Name: "Upstream", Version: "v1", Source: "https://example.com/up", Paths: []string{"ui", "ui/button.tsx"}, text: "their licence"}
	pkgs, err := copiedPackages(root, []copiedCode{c})
	if err != nil {
		t.Fatal(err)
	}
	got, err := renderNotices("groundfog", pkgs, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, got, "Upstream v1 (copied code)\n    https://example.com/up\n", "their licence")

	gone := c
	gone.Paths = []string{"ui", "ui/gone.tsx"}
	_, err = copiedPackages(root, []copiedCode{gone})
	wantError(t, err, "Upstream", "ui/gone.tsx")
	_, err = copiedPackages(root, []copiedCode{{Name: "Upstream", text: "x"}})
	wantError(t, err, "Upstream", "paths")
}

// The code the committed index says was copied here is still here.
func TestCopiedCodeIndexed(t *testing.T) {
	ix, err := readLicenceIndex("../../" + licencesDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := copiedPackages("../..", ix.Copied); err != nil {
		t.Error(err)
	}
}

// The Go modules are the union over the release platforms, and the standard
// library comes with them.
func TestGoPackages(t *testing.T) {
	pkgs, err := goPackages("../..", "./cmd/groundfog", releasePlatforms)
	if err != nil {
		t.Fatal(err)
	}
	got, err := renderNotices("groundfog", pkgs, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	wantAll(t, got, "Go standard library go1.", "\ngithub.com/Microsoft/go-winio v",
		"https://proxy.golang.org/github.com/!microsoft/go-winio/@v/v", "https://proxy.golang.org/github.com/hashicorp/yamux/@v/v",
		"Mozilla Public License", "internal/third_party/uritemplates\n", "Copyright 2014 gRPC authors.",
		"Sun Microsystems", "Vita Nuova", "fiat-crypto", "John D. Polstra")
	if strings.Contains(got, "groundfog.dev") {
		t.Error("groundfog's own module is among the third-party ones")
	}

	echo, err := goPackages("../..", "./cmd/groundfog-echo", echoPlatforms)
	if err != nil {
		t.Fatal(err)
	}
	if len(echo) != 1 || !strings.HasPrefix(echo[0].name, "Go standard library") {
		t.Errorf("groundfog-echo links %d packages, want the standard library alone", len(echo))
	}
}

// Homebrew moves Go's LICENSE out of GOROOT, to the directory above it.
func TestHomebrewGoLicence(t *testing.T) {
	const src = "libexec/src/fmt/print.go"
	for name, tt := range map[string]struct {
		files map[string]string
		root  string
		want  string // the licence text, or "" for none
	}{
		"homebrew":     {map[string]string{src: "x", "LICENSE": "package licence"}, "libexec", "package licence"},
		"own licence":  {map[string]string{src: "x", "LICENSE": "package licence", "libexec/LICENSE": "own"}, "libexec", "own"},
		"not homebrew": {map[string]string{"go/src/fmt/print.go": "x", "LICENSE": "package licence"}, "go", ""},
		"no licence":   {map[string]string{src: "x"}, "libexec", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(writeFixture(t, tt.files), tt.root)
			std := &shippedPackage{name: "Go standard library", version: "go1.2.3", source: "https://example.com/go", root: root, licencePath: homebrewGoLicence(root)}
			std.addFile(filepath.Join(root, "src", "fmt", "print.go"))
			got, err := renderNotices("groundfog", []*shippedPackage{std}, nil, true)
			if tt.want == "" {
				wantError(t, err, "Go standard library go1.2.3 has no licence text")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			wantAll(t, got, "Go standard library go1.2.3\n    https://example.com/go\n", "\n"+tt.want+"\n")
			if tt.want == "own" && strings.Contains(got, "package licence") {
				t.Errorf("the licence above GOROOT is used although GOROOT has its own:\n%s", got)
			}
		})
	}
}

// releasePlatforms and echoPlatforms are what the justfile builds.
func TestNoticesPlatforms(t *testing.T) {
	just := readRepoFile(t, "justfile")
	for _, p := range releasePlatforms {
		goos, goarch, _ := strings.Cut(p, "/")
		wantAll(t, just, `(cross-one "`+goos+`" "`+goarch+`" version)`)
	}
	if n := strings.Count(just, `" version)`); n != len(releasePlatforms) {
		t.Errorf("the justfile's cross builds %d platforms, releasePlatforms has %d", n, len(releasePlatforms))
	}
	for _, p := range echoPlatforms {
		wantAll(t, just, `(echo-one "`+strings.TrimPrefix(p, "linux/")+`")`)
	}
	if n := strings.Count(just, `(echo-one "`); n != len(echoPlatforms) {
		t.Errorf("the justfile's echo-dist builds %d platforms, echoPlatforms has %d", n, len(echoPlatforms))
	}
}
