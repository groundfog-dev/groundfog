package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	// licencesDir holds index.json, what the generator can't read from the
	// packages themselves, and the licence texts it names.
	licencesDir = "internal/devtool/licences"
	// addonsDir is what services/gke embeds.
	addonsDir = "services/gke/addons"
	// bundledFilesName is the console build's list of the files in its
	// bundle, in console/ (console/scripts/bundled-files.ts).
	bundledFilesName = "bundled-files.json"
)

// releasePlatforms are those of the justfile's cross, and echoPlatforms
// those of its echo-dist.
var (
	releasePlatforms = []string{"linux/amd64", "linux/arm64", "darwin/arm64", "darwin/amd64", "windows/amd64", "windows/arm64"}
	echoPlatforms    = []string{"linux/amd64", "linux/arm64"}
)

// runNotices writes the Third-party notices (ADR 0105) of groundfog, where
// internal/notices embeds them, or of groundfog-echo, where its image copies
// them from. Run from the repository's root. A failure leaves no file, so
// no build ships an earlier run's.
func runNotices(args []string) error {
	if len(args) != 1 || args[0] != "groundfog" && args[0] != "groundfog-echo" {
		return errors.New("usage: notices groundfog|groundfog-echo")
	}
	out, generate := "internal/notices/dist/THIRD-PARTY-NOTICES.txt", groundfogNotices
	if args[0] == "groundfog-echo" {
		out, generate = "dist-echo/THIRD-PARTY-NOTICES.txt", echoNotices
	}
	if err := os.Remove(out); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	text, err := generate()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, []byte(text), 0o644); err != nil {
		return err
	}
	fmt.Printf("notices: wrote %s (%d KiB)\n", out, len(text)/1024)
	return nil
}

func groundfogNotices() (string, error) {
	ix, err := readLicenceIndex(licencesDir)
	if err != nil {
		return "", err
	}
	mods, err := goPackages(".", "./cmd/groundfog", releasePlatforms)
	if err != nil {
		return "", err
	}
	npm, err := npmPackages("console")
	if err != nil {
		return "", err
	}
	addons, err := addonPackages(addonsDir, ix.Addons)
	if err != nil {
		return "", err
	}
	copied, err := copiedPackages(".", ix.Copied)
	if err != nil {
		return "", err
	}
	return renderNotices("groundfog", slices.Concat(mods, npm, addons, copied), ix.Copies, true)
}

func echoNotices() (string, error) {
	ix, err := readLicenceIndex(licencesDir)
	if err != nil {
		return "", err
	}
	mods, err := goPackages(".", "./cmd/groundfog-echo", echoPlatforms)
	if err != nil {
		return "", err
	}
	// The copies are judged unused against groundfog's packages, not these.
	return renderNotices("groundfog-echo", mods, ix.Copies, false)
}

// licenceIndex is licencesDir's index.json.
type licenceIndex struct {
	// Copies are the licence texts of shipped packages that contain none,
	// by shippedPackage.key.
	Copies map[string]licenceCopy `json:"copies"`
	// Addons says where each file of addonsDir came from, by file name.
	Addons map[string]addonOrigin `json:"addons"`
	// Copied is the third-party code copied into groundfog's own sources,
	// which no tool can recognise.
	Copied []copiedCode `json:"copied"`
}

// licenceCopy is a committed licence text. It is not a Scan exception: it
// states a fact, so it has no expiry.
type licenceCopy struct {
	// Licence is the package's declared licence when the copy was made.
	Licence string `json:"licence"`
	// Source is where the text was copied from. Standard says instead that
	// upstream publishes none, and it is Licence's standard text.
	Source   string `json:"source"`
	Standard bool   `json:"standard"`
	File     string `json:"file"` // in licencesDir
	text     string
}

// addonOrigin marks an embedded manifest as groundfog's own (Own alone) or
// as third-party, with its version, where it came from and its licence text.
type addonOrigin struct {
	Own     bool   `json:"own"`
	Name    string `json:"name"`
	Version string `json:"version"`
	Source  string `json:"source"`
	File    string `json:"file"` // in licencesDir
	text    string
}

// copiedCode is third-party code that groundfog's sources contain, changed
// or not.
type copiedCode struct {
	Name    string   `json:"name"`
	Version string   `json:"version"`
	Source  string   `json:"source"`
	Paths   []string `json:"paths"` // from the repository's root
	File    string   `json:"file"`  // in licencesDir
	text    string
}

// readLicenceIndex reads dir's index.json and the texts it names.
func readLicenceIndex(dir string) (licenceIndex, error) {
	var ix licenceIndex
	b, err := os.ReadFile(filepath.Join(dir, "index.json"))
	if err != nil {
		return ix, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ix); err != nil {
		return ix, fmt.Errorf("%s/index.json: %w", dir, err)
	}
	for key, c := range ix.Copies {
		if c.text, err = readText(dir, c.File); err != nil {
			return ix, fmt.Errorf("%s/index.json: %s: %w", dir, key, err)
		}
		ix.Copies[key] = c
	}
	for name, a := range ix.Addons {
		if a.Own {
			continue
		}
		if a.text, err = readText(dir, a.File); err != nil {
			return ix, fmt.Errorf("%s/index.json: %s: %w", dir, name, err)
		}
		ix.Addons[name] = a
	}
	for i, c := range ix.Copied {
		if ix.Copied[i].text, err = readText(dir, c.File); err != nil {
			return ix, fmt.Errorf("%s/index.json: %s: %w", dir, c.Name, err)
		}
	}
	return ix, nil
}

func readText(dir, file string) (string, error) {
	if file == "" {
		return "", errors.New("no licence text file named")
	}
	b, err := os.ReadFile(filepath.Join(dir, file))
	if err == nil && len(bytes.TrimSpace(b)) == 0 {
		err = fmt.Errorf("%s is empty", file)
	}
	return string(b), err
}

// shippedPackage is a third-party package that a release contains code of.
type shippedPackage struct {
	kind    string // "npm", "Go module", "embedded manifest", "copied code", or "" for the standard library
	name    string
	version string
	source  string // the URL of its source
	licence string // what it declares, which only npm packages do
	// root is its directory, and files those in it that ship. The licences
	// in their directories, and those directories' parents, apply.
	root  string
	files map[string]bool
	// licencePath is its licence file, when that is outside root.
	licencePath string
	// text is its licence, for a package that is not on disk (root is "").
	text string
}

func (p *shippedPackage) addFile(file string) {
	if p.files == nil {
		p.files = map[string]bool{}
	}
	p.files[file] = true
}

// key names the package in licenceIndex.Copies. A Go module declares no
// licence that could show a change, so its key has the version, and a copy
// is looked at again with each one.
func (p *shippedPackage) key() string {
	if p.kind == "npm" {
		return "npm:" + p.name
	}
	return "go:" + p.name + "@" + p.version
}

func (p *shippedPackage) label() string {
	s := p.name + " " + p.version
	switch {
	case p.licence != "":
		return fmt.Sprintf("%s (%s, %s)", s, p.kind, p.licence)
	case p.kind != "":
		return fmt.Sprintf("%s (%s)", s, p.kind)
	}
	return s
}

var (
	// LICENSE, LICENCE.md, UNLICENSE, MIT-LICENSE.txt, index.js.LICENSE.txt, COPYING.
	licenceFile = regexp.MustCompile(`(?i)^(.*[-_.])?(un)?licen[sc]es?([-_.].*)?$|^copying`)
	// Also NOTICE, COPYRIGHT, CopyrightNotice.txt, ThirdPartyNotices.txt.
	noticeFile = regexp.MustCompile(`(?i)^(notice|copyright|third.?party)`)
	codeFile   = regexp.MustCompile(`(?i)\.(go|s|c|h|[cm]?[jt]sx?|json|map|css|ya?ml)$`)
)

// notice is a licence or notice that applies to a shipped package.
type notice struct {
	below  string // its directory below the package's root, "." for the root
	header bool   // from a source file's header, not a file of its own
	text   string
}

func (n notice) where() string {
	switch {
	case n.header && n.below == ".":
		return ", in source files"
	case n.header:
		return ", in source files of " + n.below
	case n.below != ".":
		return ", " + n.below
	}
	return ""
}

// notices returns the licence and notice files in the directories of p's
// shipped files and their parents, up to p's root, the licences that only
// those files' headers have, and whether the root has a licence or
// licencePath names one.
func (p *shippedPackage) notices() ([]notice, bool, error) {
	dirs := map[string]bool{".": true}
	for file := range p.files {
		rel, err := filepath.Rel(p.root, filepath.Dir(file))
		if err != nil || !filepath.IsLocal(rel) {
			return nil, false, fmt.Errorf("%s: %s is not in %s", p.label(), file, p.root)
		}
		for ; rel != "."; rel = filepath.Dir(rel) {
			dirs[rel] = true
		}
	}
	var out []notice
	licensed := false
	for rel := range dirs {
		entries, err := os.ReadDir(filepath.Join(p.root, rel))
		if err != nil {
			return nil, false, err
		}
		for _, e := range entries {
			name := e.Name()
			isLicence := licenceFile.MatchString(name)
			if e.IsDir() || codeFile.MatchString(name) || !isLicence && !noticeFile.MatchString(name) {
				continue
			}
			b, err := os.ReadFile(filepath.Join(p.root, rel, name))
			if err != nil {
				return nil, false, err
			}
			if len(bytes.TrimSpace(b)) == 0 {
				continue
			}
			licensed = licensed || isLicence && rel == "."
			out = append(out, notice{below: filepath.ToSlash(rel), text: string(b)})
		}
	}
	if p.licencePath != "" {
		b, err := os.ReadFile(p.licencePath)
		if err != nil {
			return nil, false, err
		}
		if len(bytes.TrimSpace(b)) > 0 {
			licensed = true
			out = append(out, notice{below: ".", text: string(b)})
		}
	}
	var said strings.Builder // what the files above say, to not repeat it
	for _, n := range out {
		said.WriteString(words(n.text) + "\n")
	}
	for file := range p.files {
		b, err := os.ReadFile(file)
		if err != nil {
			return nil, false, err
		}
		rel, err := filepath.Rel(p.root, filepath.Dir(file))
		if err != nil {
			return nil, false, err
		}
		for _, text := range headerLicences(string(b)) {
			if !strings.Contains(said.String(), words(text)) {
				out = append(out, notice{below: filepath.ToSlash(rel), header: true, text: text})
			}
		}
	}
	return out, licensed, nil
}

var (
	// A comment: a run of // lines, or a /* */ that starts its line.
	comment = regexp.MustCompile(`(?m)(?:^[ \t]*//.*\n?)+|^[ \t]*/\*(?s:.*?)\*/`)
	// What starts or ends a comment's line, and rules such as "====".
	commentMark = regexp.MustCompile(`(?m)^[ \t]*(?://+|/\*+!?|\*+/|\*+)?|\*+/[ \t]*$|[ \t\r]+$`)
	commentRule = regexp.MustCompile(`(?m)^[ \t]*[=*#-]{4,}[ \t]*\n?`)
	// The start of a whole licence, not a reference to one ("Licensed
	// under ..."), whose text the package's own file has.
	licenceGrant = regexp.MustCompile(`(?i)permission\s+is\s+hereby\s+granted|permission\s+to\s+use,\s+copy|redistribution\s+and\s+use`)
	// A paragraph that belongs to a licence.
	licenceTalk = regexp.MustCompile(`(?i)copyright|permission|redistribution|warrant|liab|is\s+preserved`)
	blankLines  = regexp.MustCompile(`\n(?:[ \t]*\n)+`)
	notWord     = regexp.MustCompile(`[^\pL\pN]+`)
)

// words is s without its layout and punctuation, to compare texts.
func words(s string) string {
	return strings.TrimSpace(strings.ToLower(notWord.ReplaceAllString(s, " ")))
}

// headerLicences returns the licences written out in source's comments. A
// comment can go on to other things, so each is cut to its paragraphs from
// the first to the last that talk of a licence.
func headerLicences(source string) []string {
	if !licenceGrant.MatchString(commentMark.ReplaceAllString(source, "")) {
		return nil
	}
	var out []string
	for _, c := range comment.FindAllString(strings.ReplaceAll(source, "\r\n", "\n"), -1) {
		text := commentRule.ReplaceAllString(commentMark.ReplaceAllString(c, ""), "\n")
		if !licenceGrant.MatchString(text) {
			continue
		}
		paras := blankLines.Split(strings.Trim(text, "\n"), -1)
		first := slices.IndexFunc(paras, licenceTalk.MatchString)
		last := first
		for i, p := range paras {
			if licenceTalk.MatchString(p) {
				last = i
			}
		}
		out = append(out, unindent(strings.Join(paras[first:last+1], "\n\n")))
	}
	return out
}

// unindent removes the spaces that start every line of s.
func unindent(s string) string {
	lines := strings.Split(s, "\n")
	indent := -1
	for _, l := range lines {
		if n := len(l) - len(strings.TrimLeft(l, " \t")); l != "" && (indent < 0 || n < indent) {
			indent = n
		}
	}
	for i, l := range lines {
		if l != "" {
			lines[i] = l[indent:]
		}
	}
	return strings.Join(lines, "\n")
}

// renderNotices returns the notices of pkgs, each text once, under the
// packages it applies to. It fails, naming every problem, when a package
// has no licence text and no copy, when a copy was made for another
// declared licence and, with judgeUnused, when no package needs a copy.
func renderNotices(product string, pkgs []*shippedPackage, copies map[string]licenceCopy, judgeUnused bool) (string, error) {
	var problems []string
	labels := map[string]map[string]bool{} // by text
	add := func(text, label string) {
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.TrimRightFunc(strings.TrimLeft(text, "\n"), unicode.IsSpace)
		if labels[text] == nil {
			labels[text] = map[string]bool{}
		}
		labels[text][label] = true
	}
	used := map[string]bool{}
	for _, p := range pkgs {
		source := "\n    " + p.source
		if p.root == "" {
			add(p.text, p.label()+source)
			continue
		}
		found, licensed, err := p.notices()
		if err != nil {
			return "", err
		}
		for _, n := range found {
			add(n.text, p.label()+n.where()+source)
		}
		if licensed {
			continue
		}
		c, ok := copies[p.key()]
		if !ok {
			problems = append(problems, fmt.Sprintf("%s has no licence text: add a copy to %s, as %q in index.json", p.label(), licencesDir, p.key()))
			continue
		}
		used[p.key()] = true
		if p.kind == "npm" && c.Licence != p.licence {
			problems = append(problems, fmt.Sprintf("%s declares %q, but the copy in %s is for %q: replace it", p.label(), p.licence, licencesDir, c.Licence))
		}
		switch {
		case c.Standard == (c.Source != ""):
			problems = append(problems, fmt.Sprintf("%s: %q needs either a source or standard: true", licencesDir, p.key()))
		case c.Standard:
			add(c.text, fmt.Sprintf("%s%s\n    %s publishes no licence text; this is the standard %s text", p.label(), source, p.name, c.Licence))
		default:
			add(c.text, p.label()+source+"\n    Licence text from "+c.Source)
		}
	}
	if judgeUnused {
		for key := range copies {
			if !used[key] {
				problems = append(problems, fmt.Sprintf("%s has a copy for %q, which is not shipped or has its own text: remove it", licencesDir, key))
			}
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return "", errors.New("\n  " + strings.Join(problems, "\n  "))
	}

	type section struct{ labels, text string }
	var sections []section
	for text, set := range labels {
		var list []string
		for l := range set {
			list = append(list, l)
		}
		slices.Sort(list)
		sections = append(sections, section{strings.Join(list, "\n"), text})
	}
	slices.SortFunc(sections, func(a, b section) int {
		return strings.Compare(a.labels+"\x00"+a.text, b.labels+"\x00"+b.text)
	})
	var b strings.Builder
	fmt.Fprintf(&b, "Third-party notices\n\n%s includes the third-party code below. Each text applies to the\npackages listed above it, whose source is at the URL under each name.\n", product)
	rule := strings.Repeat("=", 78)
	for _, s := range sections {
		fmt.Fprintf(&b, "\n%s\n%s\n%s\n\n%s\n", rule, s.labels, rule, s.text)
	}
	return b.String(), nil
}

// goPackages returns the Go modules that cmd, a package of the module in
// dir, links on any of platforms, and the standard library.
func goPackages(dir, cmd string, platforms []string) ([]*shippedPackage, error) {
	env, err := output(dir, "go", "env", "GOROOT", "GOVERSION")
	if err != nil {
		return nil, fmt.Errorf("go env: %v: %s", err, env)
	}
	goroot, version, _ := strings.Cut(env, "\n")
	// GOVERSION can go on to name experiments.
	version, _, _ = strings.Cut(strings.TrimSpace(version), " ")
	goroot = strings.TrimSpace(goroot)
	std := &shippedPackage{name: "Go standard library", version: version, source: "https://github.com/golang/go/tree/" + version, root: goroot, licencePath: homebrewGoLicence(goroot)}
	pkgs := []*shippedPackage{std}
	mods := map[string]*shippedPackage{}
	type module struct {
		Path, Version, Dir string
		Main               bool
		Replace            *module
	}
	for _, platform := range platforms {
		goos, goarch, _ := strings.Cut(platform, "/")
		list := exec.Command("go", "list", "-deps", "-json=ImportPath,Dir,Standard,Module,GoFiles,SFiles,HFiles", cmd)
		list.Dir = dir
		list.Env = append(os.Environ(), "GOOS="+goos, "GOARCH="+goarch, "CGO_ENABLED=0")
		list.Stderr = os.Stderr
		out, err := list.Output()
		if err != nil {
			return nil, fmt.Errorf("go list for %s: %w", platform, err)
		}
		dec := json.NewDecoder(bytes.NewReader(out))
		for {
			var p struct {
				ImportPath, Dir         string
				Standard                bool
				Module                  *module
				GoFiles, SFiles, HFiles []string
			}
			if err := dec.Decode(&p); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, fmt.Errorf("go list for %s: %w", platform, err)
			}
			addFiles := func(to *shippedPackage) {
				for _, f := range slices.Concat(p.GoFiles, p.SFiles, p.HFiles) {
					to.addFile(filepath.Join(p.Dir, f))
				}
			}
			if p.Standard {
				addFiles(std)
				continue
			}
			m := p.Module
			if m == nil || m.Main {
				continue
			}
			if m.Replace != nil {
				m = m.Replace
			}
			if m.Version == "" || m.Dir == "" {
				return nil, fmt.Errorf("%s: module %s has no version or no source on disk", p.ImportPath, m.Path)
			}
			s := mods[m.Path]
			if s == nil {
				s = &shippedPackage{kind: "Go module", name: m.Path, version: m.Version, source: moduleSource(m.Path, m.Version), root: m.Dir}
				mods[m.Path] = s
				pkgs = append(pkgs, s)
			}
			addFiles(s)
		}
	}
	return pkgs, nil
}

// homebrewGoLicence returns the path of Go's licence when goroot is
// Homebrew's, which is the libexec directory of its package and has the
// LICENSE moved out next to it, or "" when goroot has its own.
func homebrewGoLicence(goroot string) string {
	if filepath.Base(goroot) != "libexec" {
		return ""
	}
	if _, err := os.Stat(filepath.Join(goroot, "LICENSE")); err == nil {
		return ""
	}
	path := filepath.Join(filepath.Dir(goroot), "LICENSE")
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// moduleSource is the URL of the source that the go command builds, which
// MPL-2.0 asks for. The module proxy writes a capital as ! and its lower
// case.
func moduleSource(path, version string) string {
	escape := func(s string) string {
		var b strings.Builder
		for _, r := range s {
			if unicode.IsUpper(r) {
				b.WriteByte('!')
				r = unicode.ToLower(r)
			}
			b.WriteRune(r)
		}
		return b.String()
	}
	return "https://proxy.golang.org/" + escape(path) + "/@v/" + escape(version) + ".zip"
}

// npmPackageDir matches the installed package that a file belongs to: the
// innermost, as pnpm nests node_modules.
var npmPackageDir = regexp.MustCompile(`^(?:.*/)?node_modules/(?:@[^/]+/)?[^/]+`)

// npmPackages returns the npm packages with code in the Web console's
// bundle, from the list its build left in console.
func npmPackages(console string) ([]*shippedPackage, error) {
	b, err := os.ReadFile(filepath.Join(console, bundledFilesName))
	if err != nil {
		return nil, fmt.Errorf("%w (just console writes it)", err)
	}
	var files []string
	if err := json.Unmarshal(b, &files); err != nil {
		return nil, fmt.Errorf("%s: %w", bundledFilesName, err)
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%s lists no files", bundledFilesName)
	}
	var pkgs []*shippedPackage
	byDir := map[string]*shippedPackage{}
	for _, f := range files {
		dir := npmPackageDir.FindString(f)
		if dir == "" {
			return nil, fmt.Errorf("the console's bundle includes %q, which is in no npm package: map it to one in console/scripts/bundled-files.ts", f)
		}
		p := byDir[dir]
		if p == nil {
			if p, err = npmPackage(filepath.Join(console, filepath.FromSlash(dir))); err != nil {
				return nil, err
			}
			byDir[dir] = p
			pkgs = append(pkgs, p)
		}
		p.addFile(filepath.Join(console, filepath.FromSlash(f)))
	}
	return pkgs, nil
}

func npmPackage(dir string) (*shippedPackage, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, err
	}
	var m struct {
		Name, Version, License string
		Repository             json.RawMessage
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(dir, "package.json"), err)
	}
	source := repositoryURL(m.Repository)
	if source == "" {
		source = "https://www.npmjs.com/package/" + m.Name + "/v/" + m.Version
	}
	return &shippedPackage{kind: "npm", name: m.Name, version: m.Version, source: source, licence: m.License, root: dir}, nil
}

var githubShorthand = regexp.MustCompile(`^(github:)?([\w.-]+/[\w.-]+)$`)

// repositoryURL is the https URL of a package.json repository field, a
// string or an object with a url, or "" for one it can't read.
func repositoryURL(field json.RawMessage) string {
	var s string
	if json.Unmarshal(field, &s) != nil {
		var o struct{ URL string }
		if json.Unmarshal(field, &o) != nil {
			return ""
		}
		s = o.URL
	}
	if m := githubShorthand.FindStringSubmatch(s); m != nil {
		s = "https://github.com/" + m[2]
	}
	s = strings.TrimPrefix(s, "git+")
	for _, prefix := range []string{"git@github.com:", "ssh://git@github.com/", "git://github.com/"} {
		if rest, ok := strings.CutPrefix(s, prefix); ok {
			s = "https://github.com/" + rest
		}
	}
	if !strings.HasPrefix(s, "https://") {
		return ""
	}
	return strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
}

// addonPackages returns the third-party manifests in dir, the files GKE's
// add-ons embed. It fails unless marked says where each file, and no
// other, came from. A third-party file's version must be in its name or
// its content, so that an update can't leave the old one here.
func addonPackages(dir string, marked map[string]addonOrigin) ([]*shippedPackage, error) {
	var problems []string
	var pkgs []*shippedPackage
	seen := map[string]bool{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		name := filepath.ToSlash(rel)
		seen[name] = true
		a, ok := marked[name]
		third := a
		third.Own = false
		switch {
		case !ok:
			problems = append(problems, name+" is marked neither third-party nor groundfog's own")
			return nil
		case a.Own:
			if third != (addonOrigin{}) {
				problems = append(problems, name+" is marked both third-party and groundfog's own")
			}
			return nil
		case a.Name == "" || a.Version == "" || a.Source == "" || a.text == "":
			problems = append(problems, name+" needs a name, a version, a source and a licence text, or own: true")
			return nil
		}
		content, err := readManifest(path)
		if err != nil {
			return err
		}
		if !strings.Contains(name, a.Version) && !bytes.Contains(content, []byte(a.Version)) {
			problems = append(problems, fmt.Sprintf("%s is marked %s %s, which neither its name nor its content says", name, a.Name, a.Version))
		}
		pkgs = append(pkgs, &shippedPackage{kind: "embedded manifest", name: a.Name, version: a.Version, source: a.Source, text: a.text})
		return nil
	})
	if err != nil {
		return nil, err
	}
	for name := range marked {
		if !seen[name] {
			problems = append(problems, name+" is marked, but is not there")
		}
	}
	if len(problems) > 0 {
		slices.Sort(problems)
		return nil, fmt.Errorf("%s/index.json, addons:\n  %s", licencesDir, strings.Join(problems, "\n  "))
	}
	return pkgs, nil
}

// copiedPackages returns the packages of copied, whose paths are below
// root. It fails on one that is gone, so an entry goes with its code.
func copiedPackages(root string, copied []copiedCode) ([]*shippedPackage, error) {
	var problems []string
	var pkgs []*shippedPackage
	for _, c := range copied {
		if c.Name == "" || c.Version == "" || c.Source == "" || len(c.Paths) == 0 || c.text == "" {
			problems = append(problems, fmt.Sprintf("%q needs a name, a version, a source, paths and a licence text", c.Name))
		}
		for _, p := range c.Paths {
			if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(p))); err != nil {
				// p as index.json has it: err has the system's separators.
				problems = append(problems, fmt.Sprintf("%s: %s: %v", c.Name, p, err))
			}
		}
		pkgs = append(pkgs, &shippedPackage{kind: "copied code", name: c.Name, version: c.Version, source: c.Source, text: c.text})
	}
	if len(problems) > 0 {
		return nil, fmt.Errorf("%s/index.json, copied:\n  %s", licencesDir, strings.Join(problems, "\n  "))
	}
	return pkgs, nil
}

// readManifest reads the file at path, gunzipped if it ends in .gz.
func readManifest(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err != nil || !strings.HasSuffix(path, ".gz") {
		return b, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return io.ReadAll(zr)
}
