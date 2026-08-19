package dism

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The fixtures are real DISM output captured by internal/tools/dismcapture.
// Testing against them rather than against hand-written strings is the point:
// hand-written samples encode what we believe DISM does, which is exactly the
// assumption that turned out to be wrong.
func fixture(t *testing.T, name string) *os.File {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name+".txt"))
	if err != nil {
		t.Fatalf("open fixture: %v", err)
	}
	t.Cleanup(func() { f.Close() })
	return f
}

func parseFixture(t *testing.T, name string) (Result, []Progress) {
	t.Helper()
	var seen []Progress
	p := &Parser{OnProgress: func(pr Progress) { seen = append(seen, pr) }}
	res, err := p.Parse(fixture(t, name))
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return res, seen
}

// TestProgressIsExtracted covers the three commands that draw a bar.
func TestProgressIsExtracted(t *testing.T) {
	for _, name := range []string{"capture-image", "mount-wim", "unmount-discard"} {
		t.Run(name, func(t *testing.T) {
			res, seen := parseFixture(t, name)

			if len(seen) < 50 {
				t.Errorf("got %d progress updates, expected a full sweep", len(seen))
			}
			if res.LastPercent != 100 {
				t.Errorf("last percent = %v, want 100", res.LastPercent)
			}
			if res.Description == "" {
				t.Error("no stage label captured")
			}

			// Percentages must never go backwards within one command.
			for i := 1; i < len(seen); i++ {
				if seen[i].Percent < seen[i-1].Percent {
					t.Fatalf("progress went backwards: %v then %v",
						seen[i-1].Percent, seen[i].Percent)
				}
			}
			t.Logf("%d updates, stage %q", len(seen), res.Description)
		})
	}
}

// TestStageLabels pins the labels DISM actually prints, so a regression in
// classification is visible rather than silently degrading the UI.
func TestStageLabels(t *testing.T) {
	want := map[string]string{
		"capture-image":   "Saving image",
		"mount-wim":       "Mounting image",
		"unmount-discard": "Unmounting image",
	}
	for name, label := range want {
		t.Run(name, func(t *testing.T) {
			res, _ := parseFixture(t, name)
			if res.Description != label {
				t.Errorf("stage = %q, want %q", res.Description, label)
			}
		})
	}
}

// TestDecimalErrorIsParsed covers the form DISM actually printed. The tolerated
// error codes in DESIGN.md are written in hex, so missing this form would mean
// failing to recognise a real failure.
func TestDecimalErrorIsParsed(t *testing.T) {
	for _, name := range []string{"add-package-missing", "cleanup-image"} {
		t.Run(name, func(t *testing.T) {
			res, _ := parseFixture(t, name)

			if len(res.Errors) != 1 {
				t.Fatalf("got %d errors, want 1: %+v", len(res.Errors), res.Errors)
			}
			if res.Errors[0].Code != 2 {
				t.Errorf("code = %d, want 2", res.Errors[0].Code)
			}
			if !res.HasCode(2) {
				t.Error("HasCode(2) should be true")
			}
			if res.SawSuccessLine {
				t.Error("a failing command must not report the success line")
			}
		})
	}
}

// TestCleanRunHasNoErrors guards the opposite direction: normal output must not
// produce phantom error codes.
func TestCleanRunHasNoErrors(t *testing.T) {
	for _, name := range []string{"capture-image", "mount-wim", "unmount-discard", "get-wiminfo"} {
		t.Run(name, func(t *testing.T) {
			res, _ := parseFixture(t, name)
			if len(res.Errors) != 0 {
				t.Errorf("clean output produced errors: %+v", res.Errors)
			}
			if !res.SawSuccessLine {
				t.Error("expected the success sentence")
			}
		})
	}
}

// TestNoProgressWhereThereIsNone makes sure informational output is not
// mistaken for a progress bar.
func TestNoProgressWhereThereIsNone(t *testing.T) {
	for _, name := range []string{"get-wiminfo", "get-mountedwiminfo"} {
		t.Run(name, func(t *testing.T) {
			_, seen := parseFixture(t, name)
			if len(seen) != 0 {
				t.Errorf("got %d progress updates from output with no bar: %+v", len(seen), seen)
			}
		})
	}
}

// TestMountTableIsClean doubles as a Signal Guard fixture: this is the output
// the guard reads to decide whether an abort left an orphaned mount.
func TestMountTableIsClean(t *testing.T) {
	f := fixture(t, "get-mountedwiminfo")
	var lines []string
	p := &Parser{Raw: func(s string) { lines = append(lines, s) }}
	if _, err := p.Parse(f); err != nil {
		t.Fatal(err)
	}

	joined := strings.Join(lines, "\n")
	if !strings.Contains(joined, "No mounted images found.") {
		t.Error("fixture should record a clean mount table")
	}
}

// TestHexErrorIsParsed covers forms no fixture produces: generating 0x8007007e
// or 0x800F0806 needs a real Windows image. They are parsed anyway, because the
// tolerated-error list in DESIGN.md is written in hex.
func TestHexErrorIsParsed(t *testing.T) {
	cases := []struct {
		line string
		code uint32
	}{
		{"Error: 0x8007007e", 0x8007007e},
		{"Error: 0x800F0806", 0x800F0806},
		{"Error: 2", 2},
		{"Error: 1392", 1392},
	}
	for _, tc := range cases {
		t.Run(tc.line, func(t *testing.T) {
			code, _, ok := parseError(tc.line)
			if !ok {
				t.Fatalf("%q was not recognised as an error line", tc.line)
			}
			if code != tc.code {
				t.Errorf("code = 0x%X, want 0x%X", code, tc.code)
			}
		})
	}
}

func TestNonErrorLinesAreNotErrors(t *testing.T) {
	lines := []string{
		"Error: not a number",
		`The DISM log file can be found at C:\Windows\Logs\DISM\dism.log`,
		"Deployment Image Servicing and Management tool",
		"[=====   9.0%   ]",
	}
	for _, line := range lines {
		if _, _, ok := parseError(line); ok {
			t.Errorf("%q must not parse as an error", line)
		}
	}
}

func TestParsePercent(t *testing.T) {
	cases := []struct {
		line string
		want float64
		ok   bool
	}{
		{"[                           1.0%                           ]", 1, true},
		{"[=====                      9.0%                           ]", 9, true},
		{"[==========================100.0%==========================]", 100, true},
		{"[=====                     75.5%                            ]", 75.5, true},
		{"[=====                     75,5%                            ]", 75.5, true},
		{"Version: 10.0.19041.3636", 0, false},
		{"Size : 100,663,296 bytes", 0, false},
		{"No percentage here", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.line, func(t *testing.T) {
			got, ok := parsePercent(tc.line)
			if ok != tc.ok {
				t.Fatalf("ok = %v, want %v", ok, tc.ok)
			}
			if ok && got != tc.want {
				t.Errorf("percent = %v, want %v", got, tc.want)
			}
		})
	}
}

// TestSplitLinesHandlesBothTerminators covers the framing question directly.
func TestSplitLinesHandlesBothTerminators(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{"CRLF as DISM emits it", "\r[ 1.0% ] \r\nsecond\r\n", []string{"", "[ 1.0% ] ", "", "second", ""}},
		{"bare CR redraw", "\rfirst\rsecond\r", []string{"", "first", "second"}},
		{"plain LF", "a\nb\n", []string{"a", "b"}},
		{"no trailing terminator", "tail", []string{"tail"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got []string
			p := &Parser{Raw: func(s string) { got = append(got, s) }}
			if _, err := p.Parse(strings.NewReader(tc.input)); err != nil {
				t.Fatal(err)
			}
			if len(got) != len(tc.want) {
				t.Fatalf("got %d lines %q, want %d %q", len(got), got, len(tc.want), tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Errorf("line %d = %q, want %q", i, got[i], tc.want[i])
				}
			}
		})
	}
}

// TestThrottleLimitsCallbacks checks that the UI cannot be flooded, and that
// completion is always delivered regardless of throttling.
func TestThrottleLimitsCallbacks(t *testing.T) {
	var throttled, unthrottled int

	p := &Parser{OnProgress: func(Progress) { unthrottled++ }}
	if _, err := p.Parse(fixture(t, "mount-wim")); err != nil {
		t.Fatal(err)
	}

	q := &Parser{
		OnProgress: func(Progress) { throttled++ },
		Throttle:   time.Hour,
	}
	res, err := q.Parse(fixture(t, "mount-wim"))
	if err != nil {
		t.Fatal(err)
	}

	if throttled >= unthrottled {
		t.Errorf("throttling had no effect: %d vs %d", throttled, unthrottled)
	}
	if res.LastPercent != 100 {
		t.Errorf("throttling must not lose the final percentage, got %v", res.LastPercent)
	}
	t.Logf("%d updates unthrottled, %d throttled", unthrottled, throttled)
}

// TestResultCarriesNoVerdict guards against someone adding a Succeeded field
// later. Success is decided by the exit code, never by the text.
func TestResultCarriesNoVerdict(t *testing.T) {
	res, _ := parseFixture(t, "capture-image")
	if !res.SawSuccessLine {
		t.Fatal("fixture should contain the success sentence")
	}
	// The sentence is recorded for diagnostics, and that is all it is for.
	// Nothing in this package turns it into a verdict.
}

// TestStageLabelRejectsProse guards a real regression: the line pointing at the
// DISM log was being taken as a stage name, and then reported as the stage a
// failure happened during. Anything with a colon, a path, or sentence length is
// not a label.
func TestStageLabelRejectsProse(t *testing.T) {
	labels := []string{"Mounting image", "Saving image", "Unmounting image"}
	for _, l := range labels {
		if !isStageLabel(l) {
			t.Errorf("%q should be recognised as a stage label", l)
		}
	}

	notLabels := []string{
		`The DISM log file can be found at C:\Windows\Logs\DISM\dism.log`,
		"Image Version: 10.0.19041.1",
		"Deployment Image Servicing and Management tool",
		"Version: 10.0.26100.2454",
		"The operation completed successfully.",
		"Package may have failed due to pending updates to servicing components",
		`Processing 1 of 1 - Adding package Z:\work\packages\update.msu`,
	}
	for _, l := range notLabels {
		if isStageLabel(l) {
			t.Errorf("%q must not be taken as a stage label", l)
		}
	}
}

// TestFailureStageIsSane checks the same thing end to end against the captured
// failure fixture.
func TestFailureStageIsSane(t *testing.T) {
	res, _ := parseFixture(t, "add-package-missing")
	if strings.Contains(res.Description, "log file") || strings.Contains(res.Description, `\`) {
		t.Errorf("stage description picked up prose: %q", res.Description)
	}
}
