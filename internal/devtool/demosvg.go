package main

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// The README's recording (#1472) is an animated SVG drawn from what
// util-linux script logged. The session only ever appends lines, so it is
// drawn once, as one tall tape: each piece of text appears at the time it
// was written, and the tape scrolls up behind a window demoRows high. A
// session that moves the cursor or overwrites text is refused, never drawn
// wrong.

const (
	demoCols, demoRows = 100, 28

	demoLimit = 60 * time.Second      // the recording must be shorter (#1472)
	demoHold  = 6 * time.Second       // how long the end stays before the loop
	demoFrame = 40 * time.Millisecond // writes closer than this appear together

	// A wait over demoMaxWait plays in demoShortWait, and is marked.
	demoMaxWait   = 2 * time.Second
	demoShortWait = 1500 * time.Millisecond
	demoMarkGap   = 250 * time.Millisecond // keeps the marks of consecutive waits apart
)

// demoStyle is the SGR state of a piece of text. fg is the SGR code, 0 for
// the default colour.
type demoStyle struct {
	fg              int
	bold, underline bool
}

// class is the style's CSS classes.
func (s demoStyle) class() string {
	var c []string
	if s.fg != 0 {
		c = append(c, "c"+strconv.Itoa(s.fg))
	}
	if s.bold {
		c = append(c, "b")
	}
	if s.underline {
		c = append(c, "u")
	}
	return strings.Join(c, " ")
}

// apply changes s by the parameters of one SGR sequence.
func (s *demoStyle) apply(params string) error {
	for _, p := range strings.Split(params, ";") {
		n, err := strconv.Atoi(p)
		if err != nil && p != "" {
			return fmt.Errorf("unsupported SGR %q", params)
		}
		switch {
		case n == 0:
			*s = demoStyle{}
		case n == 1:
			s.bold = true
		case n == 22:
			s.bold = false
		case n == 4:
			s.underline = true
		case n == 24:
			s.underline = false
		case n == 39:
			s.fg = 0
		case demoColours[n] != "":
			s.fg = n
		default:
			return fmt.Errorf("unsupported SGR %q", params)
		}
	}
	return nil
}

// demoColours are the colours of the SGR codes a session may use, each at
// least 4.5:1 on the window's background.
var demoColours = map[int]string{
	31: "#ff7b72", 32: "#56d364", 33: "#e3b341", 34: "#79c0ff", 35: "#d2a8ff", 36: "#56d4dd", 37: "#e6edf3",
	90: "#9198a1",
}

// demoRun is text in one style, written at one time, on one line.
type demoRun struct {
	line, col int
	text      string
	style     demoStyle
	at        time.Duration
}

// demoWrite is where in the session's output a write ends, and when it
// happened.
type demoWrite struct {
	end int
	at  time.Duration
}

// demoWait is a wait the recording shortened: when it starts in the
// recording, which then plays it in demoShortWait, and how long it took.
type demoWait struct {
	at, took time.Duration
}

// shortenWaits moves the writes after each long wait forward, and returns
// the waits it shortened.
func shortenWaits(writes []demoWrite) []demoWait {
	var waits []demoWait
	var cut, prev time.Duration // cut so far; the previous write's real time
	for i := range writes {
		real := writes[i].at
		if took := real - prev; took > demoMaxWait {
			waits = append(waits, demoWait{prev - cut, took})
			cut += took - demoShortWait
		}
		writes[i].at = real - cut
		prev = real
	}
	return waits
}

// parseDemo reads script's log and timing file (the classic format: seconds
// since the last write, and its bytes).
func parseDemo(log, timing string) (body string, writes []demoWrite, err error) {
	_, body, ok := strings.Cut(log, "\n")
	if !ok || !strings.HasPrefix(log, "Script started") {
		return "", nil, errors.New("the log has no header line: is script util-linux's?")
	}
	var at time.Duration
	end := 0
	for line := range strings.Lines(timing) {
		var secs float64
		var n int
		if _, err := fmt.Sscan(line, &secs, &n); err != nil {
			return "", nil, fmt.Errorf("timing line %q: %v", line, err)
		}
		at += time.Duration(secs * float64(time.Second))
		end += n
		if k := len(writes); k > 0 && at-writes[k-1].at < demoFrame {
			writes[k-1].end = end
			continue
		}
		writes = append(writes, demoWrite{end, at})
	}
	if len(writes) == 0 || end > len(body) {
		return "", nil, fmt.Errorf("the timing file covers %d bytes of a log of %d", end, len(body))
	}
	return body[:end], writes, nil
}

// layoutDemo lays the session's output out as runs on numbered lines.
func layoutDemo(body string, writes []demoWrite) ([]demoRun, error) {
	var (
		runs      []demoRun
		style     demoStyle
		line, col int
		width     int // of the current line
		w         int
	)
	for i := 0; i < len(body); {
		for i >= writes[w].end {
			w++
		}
		at := writes[w].at
		switch c := body[i]; {
		case c == '\r':
			col = 0
			i++
		case c == '\n':
			line, col, width = line+1, 0, 0
			i++
		case c == 0x1b:
			params, _, ok := strings.Cut(body[i:], "m")
			if !ok || !strings.HasPrefix(params, "\x1b[") || strings.Trim(params[2:], "0123456789;") != "" {
				return nil, fmt.Errorf("line %d: unsupported escape sequence %.12q: only colours can be drawn", line+1, body[i:])
			}
			if err := style.apply(params[2:]); err != nil {
				return nil, fmt.Errorf("line %d: %w", line+1, err)
			}
			i += len(params) + 1
		case c < ' ' || c == 0x7f:
			return nil, fmt.Errorf("line %d: unsupported control character %q", line+1, c)
		default:
			_, size := utf8.DecodeRuneInString(body[i:])
			if col == demoCols {
				line, col, width = line+1, 0, 0
			}
			if col < width {
				return nil, fmt.Errorf("line %d: the session overwrites text, which can't be drawn", line+1)
			}
			text := body[i : i+size]
			if k := len(runs) - 1; k >= 0 && runs[k].line == line && runs[k].style == style && runs[k].at == at {
				runs[k].text += text
			} else {
				runs = append(runs, demoRun{line, col, text, style, at})
			}
			col++
			width = col
			i += size
		}
	}
	return runs, nil
}

// demoSVG draws a session recorded by util-linux script as a looping
// animated SVG.
func demoSVG(log, timing string) (string, error) {
	body, writes, err := parseDemo(log, timing)
	if err != nil {
		return "", err
	}
	waits := shortenWaits(writes)
	runs, err := layoutDemo(body, writes)
	if err != nil {
		return "", err
	}
	total := writes[len(writes)-1].at + demoHold
	if total >= demoLimit {
		return "", fmt.Errorf("the recording plays for %.0f s, not under %.0f s", total.Seconds(), demoLimit.Seconds())
	}
	return drawDemo(runs, waits, total), nil
}

// drawDemo writes the SVG. Its base state, which a reader who prefers
// reduced motion sees, is the end of the session; the keyframes hold text
// back until its time.
func drawDemo(runs []demoRun, waits []demoWait, total time.Duration) string {
	const (
		charW, lineH, fontSize = 8.4, 19, 14
		pad, bar               = 16, 36
		textW, textH           = demoCols * charW, demoRows * lineH
		width, height          = textW + 2*pad, textH + bar + 2*pad
	)
	pct := func(t time.Duration) string {
		return strconv.FormatFloat(100*float64(t)/float64(total), 'f', 3, 64) + "%"
	}

	// The tape's top line over time, and when each line scrolls away.
	type scroll struct {
		at  time.Duration
		top int
	}
	scrolls := []scroll{{}}
	for _, r := range runs {
		last := &scrolls[len(scrolls)-1]
		if top := r.line - demoRows + 1; top > last.top {
			if last.at == r.at {
				last.top = top
			} else {
				scrolls = append(scrolls, scroll{r.at, top})
			}
		}
	}
	seen := func(r demoRun) bool {
		for _, s := range scrolls {
			if s.top > r.line {
				return s.at > r.at
			}
		}
		return true
	}

	var css, text strings.Builder
	css.WriteString("text{font:" + strconv.Itoa(fontSize) + "px ui-monospace,SFMono-Regular,Menlo,Consolas,'DejaVu Sans Mono','Liberation Mono',monospace;fill:#e6edf3;white-space:pre}.b{font-weight:700}.u{text-decoration:underline}")
	for n := range 100 {
		if c := demoColours[n]; c != "" {
			fmt.Fprintf(&css, ".c%d{fill:%s}", n, c)
		}
	}
	fmt.Fprintf(&css, ".a{animation:%.2fs step-end infinite}", total.Seconds())
	css.WriteString(".tape{animation-name:tape}@keyframes tape{")
	for _, s := range scrolls {
		fmt.Fprintf(&css, "%s{transform:translateY(%dpx)}", pct(s.at), -s.top*lineH)
	}
	css.WriteString("}")

	group := -1
	var groupAt time.Duration
	for _, r := range runs {
		// Spaces draw nothing, unless underlined.
		if !r.style.underline {
			trimmed := strings.TrimLeft(r.text, " ")
			r.col += len(r.text) - len(trimmed)
			r.text = strings.TrimRight(trimmed, " ")
		}
		if r.text == "" || !seen(r) {
			continue
		}
		if group < 0 || r.at != groupAt {
			if group >= 0 {
				text.WriteString("</g>\n")
			}
			group++
			groupAt = r.at
			fmt.Fprintf(&text, `<g class="a t%d">`, group)
			fmt.Fprintf(&css, ".t%d{animation-name:t%d}@keyframes t%d{0%%{visibility:hidden}%s{visibility:visible}}", group, group, group, pct(r.at))
		}
		class := ""
		if c := r.style.class(); c != "" {
			class = ` class="` + c + `"`
		}
		// textLength keeps the columns aligned whichever font is used.
		fmt.Fprintf(&text, `<text%s x="%.1f" y="%d" textLength="%.1f">%s</text>`,
			class, float64(r.col)*charW, r.line*lineH+fontSize, float64(utf8.RuneCountInString(r.text))*charW, xmlText(r.text))
	}
	if group >= 0 {
		text.WriteString("</g>\n")
	}

	// The marks sit in the title bar, outside the session's own output.
	var marks strings.Builder
	for i, w := range waits {
		fmt.Fprintf(&css, ".w%d{animation-name:w%d}@keyframes w%d{0%%{visibility:hidden}%s{visibility:visible}%s{visibility:hidden}}",
			i, i, i, pct(w.at), pct(w.at+demoShortWait-demoMarkGap))
		fmt.Fprintf(&marks, `<g class="a w%d" visibility="hidden"><text class="c33 b" x="%.0f" y="23" text-anchor="end">%.0f s wait shortened to %.1f s</text></g>`+"\n",
			i, width-pad, w.took.Seconds(), demoShortWait.Seconds())
	}
	css.WriteString("@media (prefers-reduced-motion:reduce){.a{animation:none}}")

	var b strings.Builder
	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %d" width="%.0f" height="%d">`+"\n", width, height, width, height)
	b.WriteString("<!-- Recorded and drawn by `just demo` (docs/demo); don't edit. -->\n")
	fmt.Fprintf(&b, "<style>%s</style>\n", css.String())
	fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%.0f" height="%d" rx="10" fill="#0d1117" stroke="#59636e"/>`+"\n", width-1, height-1)
	fmt.Fprintf(&b, `<circle cx="20" cy="18" r="6" fill="#ff7b72"/><circle cx="40" cy="18" r="6" fill="#e3b341"/><circle cx="60" cy="18" r="6" fill="#56d364"/>`+"\n")
	b.WriteString(marks.String())
	fmt.Fprintf(&b, `<svg x="%d" y="%d" width="%.0f" height="%d"><g class="a tape" transform="translate(0 %d)">`+"\n", pad, bar+pad/2, textW, textH+pad/2, -scrolls[len(scrolls)-1].top*lineH)
	b.WriteString(text.String())
	b.WriteString("</g></svg>\n</svg>\n")
	return b.String()
}

// xmlText escapes s as character data.
func xmlText(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s)) // never fails on a Buffer
	return b.String()
}
