// Package dism drives dism.exe and turns its output into events the UI can
// render.
//
// The parser is deliberately separate from the runner: it is pure, works on any
// platform, and is tested against real output captured in testdata rather than
// against a live DISM. Those fixtures are the specification. If DISM's output
// shape is ever in question, capture it again with internal/tools/dismcapture
// instead of reasoning about it.
package dism

import (
	"bufio"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// percentPattern matches the percentage embedded in DISM's progress bar, which
// carries exactly one decimal: `[=====   9.0%   ]`.
//
// The comma alternative is a safety net. Every invocation passes /English,
// which pins the decimal separator to a period, but a missing flag somewhere
// should degrade to a working parser rather than a silently frozen bar.
var percentPattern = regexp.MustCompile(`(\d{1,3})[.,](\d)%`)

// errorPattern matches DISM's error line. Both forms occur: a failing command
// prints `Error: 2` in decimal, while the error codes this project tolerates by
// design are documented in hex.
var errorPattern = regexp.MustCompile(`^Error:\s*(0[xX][0-9a-fA-F]+|\d+)\s*$`)

// bannerPrefix and versionPrefix identify the two header lines DISM prints
// before doing anything.
const (
	bannerPrefix  = "Deployment Image Servicing and Management tool"
	versionPrefix = "Version:"
	successLine   = "The operation completed successfully."
)

// Progress is one point on a stage's progress bar.
type Progress struct {
	// Description is the stage label DISM printed just before the bar, such as
	// "Mounting image".
	//
	// It is cosmetic and best-effort: useful as a sub-task line in the UI, and
	// never something to branch on. Real decisions come from the exit code and
	// from what the caller asked DISM to do.
	Description string

	// Percent is 0-100.
	Percent float64
}

// Error is an error code DISM reported on stdout.
//
// Its presence does not by itself mean the command failed, and its absence does
// not mean it succeeded. The exit code is the authority; this exists so callers
// can recognise the specific codes the pipeline tolerates.
type Error struct {
	Code uint32
	Raw  string
}

// Result is what the parser observed. It deliberately carries no notion of
// success: inferring that from output is the mistake this package exists to
// avoid.
type Result struct {
	// Description is the last stage label seen.
	Description string
	// LastPercent is the highest percentage observed, which is not evidence of
	// completion.
	LastPercent float64
	// Errors are every error code seen, in order.
	Errors []Error
	// SawSuccessLine records whether DISM printed its success sentence. Kept
	// for diagnostics only.
	SawSuccessLine bool
}

// HasCode reports whether the given error code was seen.
func (r Result) HasCode(code uint32) bool {
	for _, e := range r.Errors {
		if e.Code == code {
			return true
		}
	}
	return false
}

// Parser converts a DISM output stream into events.
type Parser struct {
	// OnProgress is called for each progress update that survives throttling.
	// It may be nil.
	OnProgress func(Progress)

	// Throttle is the minimum interval between OnProgress calls. DISM emits
	// updates far faster than a terminal can usefully render, and an
	// unthrottled stream saturates the UI event loop. Zero disables throttling,
	// which is what tests want.
	Throttle time.Duration

	// Raw, when set, receives every line as it is read, before classification.
	// This is what the stage log is written from: unfiltered, so a bug report
	// contains what DISM actually said rather than what the parser understood.
	Raw func(string)
}

// Parse consumes r until EOF.
func (p *Parser) Parse(r io.Reader) (Result, error) {
	var result Result

	scanner := bufio.NewScanner(r)
	scanner.Split(SplitLines)
	// Progress bars are wide and paths can be long; the default 64 KB ceiling
	// is generous, but a single oversized line should not abort a 40-minute run.
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)

	var lastEmit time.Time

	for scanner.Scan() {
		line := scanner.Text()
		if p.Raw != nil {
			p.Raw(line)
		}

		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}

		if percent, ok := parsePercent(trimmed); ok {
			result.LastPercent = percent
			if p.OnProgress != nil {
				if p.Throttle <= 0 || time.Since(lastEmit) >= p.Throttle || percent >= 100 {
					p.OnProgress(Progress{Description: result.Description, Percent: percent})
					lastEmit = time.Now()
				}
			}
			continue
		}

		if code, raw, ok := parseError(trimmed); ok {
			result.Errors = append(result.Errors, Error{Code: code, Raw: raw})
			continue
		}

		if trimmed == successLine {
			result.SawSuccessLine = true
			continue
		}

		// Anything else that is not header noise and not a "Key : value" detail
		// line is taken as the current stage label.
		if isStageLabel(trimmed) {
			result.Description = trimmed
		}
	}

	return result, scanner.Err()
}

// SplitLines is a bufio.SplitFunc that treats both carriage return and line
// feed as terminators.
//
// Measured behaviour: under a pipe, DISM ends every progress update with CRLF,
// so the default ScanLines would in fact work. This splits on either character
// anyway, because it costs nothing and DISM attached to a console may redraw
// with bare carriage returns.
//
// It emits the token as soon as a terminator is seen rather than looking ahead
// to pair CR with LF. That produces an empty token for each CRLF, which the
// parser skips, and in exchange it can never stall waiting for a byte that a
// paused DISM has not written yet.
func SplitLines(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	for i := 0; i < len(data); i++ {
		if data[i] == '\n' || data[i] == '\r' {
			return i + 1, data[:i], nil
		}
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}

// parsePercent extracts the percentage from a progress bar line.
func parsePercent(line string) (float64, bool) {
	m := percentPattern.FindStringSubmatch(line)
	if m == nil {
		return 0, false
	}
	whole, err := strconv.Atoi(m[1])
	if err != nil {
		return 0, false
	}
	frac, err := strconv.Atoi(m[2])
	if err != nil {
		return 0, false
	}
	percent := float64(whole) + float64(frac)/10
	if percent > 100 {
		return 0, false
	}
	return percent, true
}

// parseError extracts an error code, accepting both the decimal form DISM
// prints and the hex form Microsoft documents.
func parseError(line string) (uint32, string, bool) {
	m := errorPattern.FindStringSubmatch(line)
	if m == nil {
		return 0, "", false
	}
	raw := m[1]

	base := 10
	digits := raw
	if len(raw) > 2 && (raw[1] == 'x' || raw[1] == 'X') {
		base = 16
		digits = raw[2:]
	}

	code, err := strconv.ParseUint(digits, base, 32)
	if err != nil {
		return 0, "", false
	}
	return uint32(code), raw, true
}

// isStageLabel reports whether a line announces a stage, rather than being
// header text, a detail field, or prose.
//
// The rule is deliberately narrow: a stage label carries no colon, no path
// separator, and few words. Anything looser starts classifying sentences as
// stages. The line pointing at the DISM log did exactly that, and it surfaced
// in a failure message as the stage the error supposedly happened during.
func isStageLabel(line string) bool {
	if strings.HasPrefix(line, bannerPrefix) || strings.HasPrefix(line, versionPrefix) {
		return false
	}
	// Detail fields carry a colon, and so do the Windows paths that appear in
	// explanatory lines.
	if strings.ContainsAny(line, `:\/`) {
		return false
	}
	// Sentences end in a period; stage labels do not.
	if strings.HasSuffix(line, ".") {
		return false
	}
	// A label is a few words, not a clause.
	if len(line) > 48 {
		return false
	}
	return true
}
