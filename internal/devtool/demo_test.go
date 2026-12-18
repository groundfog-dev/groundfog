package main

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// recording builds what util-linux script writes for a session: its log,
// with the header and footer lines, and its timing file. Each write is the
// seconds before it and its text.
func recording(writes ...any) (log, timing string) {
	var body, t strings.Builder
	for i := 0; i < len(writes); i += 2 {
		text := writes[i+1].(string)
		fmt.Fprintf(&t, "%v %d\n", writes[i], len(text))
		body.WriteString(text)
	}
	return "Script started on 2026-12-18 [COMMAND=\"x\"]\n" + body.String() + "\nScript done on 2026-12-18\n", t.String()
}

// svgText returns the text elements of an SVG, and fails on malformed XML.
func svgText(t *testing.T, svg string) []string {
	t.Helper()
	var texts []string
	in := false
	d := xml.NewDecoder(strings.NewReader(svg))
	for {
		tok, err := d.Token()
		if errors.Is(err, io.EOF) {
			return texts
		}
		if err != nil {
			t.Fatalf("malformed SVG: %v\n%s", err, svg)
		}
		switch tok := tok.(type) {
		case xml.StartElement:
			if in = tok.Name.Local == "text"; in {
				texts = append(texts, "")
			}
		case xml.EndElement:
			in = false
		case xml.CharData:
			if in {
				texts[len(texts)-1] += string(tok)
			}
		}
	}
}

func TestDemoSVGShowsTheSessionsOutput(t *testing.T) {
	// A write may end inside an escape sequence or a UTF-8 character.
	log, timing := recording(0.1, "\x1b[1mPlan:\x1b[0m 4 to add <&>\r\n\x1b[3", 0.5, "2mdone \xe2\x94", 0.1, "\x82\x1b[0m\r\n")
	svg, err := demoSVG(log, timing)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(svgText(t, svg), "|")
	for _, want := range []string{"Plan:", "4 to add <&>", "done │"} {
		if !strings.Contains(got, want) {
			t.Errorf("the SVG's text %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "Script") {
		t.Errorf("the SVG shows script's own lines: %q", got)
	}
}

// A wait over 2 s plays in 1.5 s, marked with how long it took.
func TestDemoSVGMarksShortenedWaits(t *testing.T) {
	log, timing := recording(0.5, "Still creating...\r\n", 10.0, "Still creating...\r\n", 1.0, "done\r\n")
	svg, err := demoSVG(log, timing)
	if err != nil {
		t.Fatal(err)
	}
	var marks []string
	for _, s := range svgText(t, svg) {
		if strings.Contains(s, "shortened") {
			marks = append(marks, s)
		}
	}
	if want := []string{"10 s wait shortened to 1.5 s"}; !slices.Equal(marks, want) {
		t.Errorf("marks %q, want %q", marks, want)
	}
	// 0.5 + 1.5 + 1 s, then the end stays for 6 s.
	if !strings.Contains(svg, "animation:9.00s ") {
		t.Errorf("the recording does not play in 9 s:\n%s", svg)
	}
}

// What the drawing can't show faithfully is an error, never a wrong picture.
func TestDemoSVGRefusesWhatItCannotDraw(t *testing.T) {
	for name, text := range map[string]string{
		"a cursor movement": "a\x1b[2Kb",
		"an overwrite":      "10%\r20%",
		"a 256-colour code": "\x1b[38;5;1mred",
		"a backspace":       "a\bb",
	} {
		log, timing := recording(0.1, text)
		if _, err := demoSVG(log, timing); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// A line longer than the window wraps, as the terminal that recorded it did.
func TestDemoSVGWrapsLongLines(t *testing.T) {
	log, timing := recording(0.1, strings.Repeat("a", demoCols)+"\r\n"+strings.Repeat("b", demoCols+3)+"\r\n")
	svg, err := demoSVG(log, timing)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{strings.Repeat("a", demoCols), strings.Repeat("b", demoCols), "bbb"}
	if got := svgText(t, svg); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

// The recording stays under the 60 s the README promises (#1472).
func TestDemoSVGRefusesALongRecording(t *testing.T) {
	var writes []any
	for range 60 {
		writes = append(writes, 1.0, "tick\r\n")
	}
	log, timing := recording(writes...)
	if _, err := demoSVG(log, timing); err == nil {
		t.Error("a recording of over a minute was drawn")
	}
}

var (
	readmeImage = regexp.MustCompile(`(?:src|srcset)="(docs/demo/[^"]+)"`)
	imgTag      = regexp.MustCompile(`<img [^>]*docs/demo/[^>]*>`)
	imgAlt      = regexp.MustCompile(`alt="[^"]{20,}"`)
	demoLength  = regexp.MustCompile(`\.a\{animation:([\d.]+)s `)
)

// TestREADMEDemo: the README shows the images `just demo` writes, each with
// alt text, and the committed recording plays in under a minute (#1472).
func TestREADMEDemo(t *testing.T) {
	readme := readRepoFile(t, "README.md")
	var images []string
	for _, m := range readmeImage.FindAllStringSubmatch(readme, -1) {
		images = append(images, m[1])
	}
	slices.Sort(images)
	want := []string{"docs/demo/console-dark.png", "docs/demo/console-light.png", "docs/demo/session.svg"}
	if !slices.Equal(images, want) {
		t.Fatalf("README.md shows %q, want %q", images, want)
	}
	for _, f := range images {
		readRepoFile(t, f)
	}
	for _, tag := range imgTag.FindAllString(readme, -1) {
		if !imgAlt.MatchString(tag) {
			t.Errorf("no alt text: %s", tag)
		}
	}
	svg := readRepoFile(t, "docs/demo/session.svg")
	svgText(t, svg) // well formed
	m := demoLength.FindStringSubmatch(svg)
	if m == nil {
		t.Fatal("docs/demo/session.svg has no animation")
	}
	if s, err := strconv.ParseFloat(m[1], 64); err != nil || s >= 60 {
		t.Errorf("the recording plays for %s s, want under 60", m[1])
	}
}

var markTimes = regexp.MustCompile(`@keyframes w\d+\{0%\{visibility:hidden\}([\d.]+)%\{visibility:visible\}([\d.]+)%`)

// Two waits in a row are two marks: the first goes before the second shows.
func TestDemoSVGSeparatesTheMarksOfConsecutiveWaits(t *testing.T) {
	log, timing := recording(0.5, "a\r\n", 10.0, "b\r\n", 10.0, "c\r\n")
	svg, err := demoSVG(log, timing)
	if err != nil {
		t.Fatal(err)
	}
	m := markTimes.FindAllStringSubmatch(svg, -1)
	if len(m) != 2 {
		t.Fatalf("%d marks, want 2", len(m))
	}
	end, _ := strconv.ParseFloat(m[0][2], 64)
	next, _ := strconv.ParseFloat(m[1][1], 64)
	if end >= next {
		t.Errorf("the first mark goes at %v%%, the second shows at %v%%", end, next)
	}
}
