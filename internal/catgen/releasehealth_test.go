package catgen

import (
	"os"
	"path/filepath"
	"testing"
)

// The fixtures are real pages captured from learn.microsoft.com. They are the
// specification: when Microsoft changes the layout, the fix is to capture a new
// page and see what breaks, not to guess at the markup.
func load(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseWindows10(t *testing.T) {
	releases, err := ParseReleaseHealth(load(t, "windows10-release-information.html"))
	if err != nil {
		t.Fatal(err)
	}

	want := map[int]struct {
		revision int
		kb       string
		extended string
	}{
		19044: {7663, "KB5120249", "2032-01-13 (IoT Enterprise only)"},
		17763: {9121, "KB5120238", "2029-01-09"},
		14393: {9418, "KB5120418", "2026-10-13"},
	}

	if len(releases) != len(want) {
		t.Errorf("parsed %d rows, want %d", len(releases), len(want))
	}
	for _, r := range releases {
		w, ok := want[r.Build]
		if !ok {
			t.Errorf("unexpected build %d", r.Build)
			continue
		}
		if r.Revision != w.revision {
			t.Errorf("build %d revision = %d, want %d", r.Build, r.Revision, w.revision)
		}
		if r.KB != w.kb {
			t.Errorf("build %d KB = %q, want %q", r.Build, r.KB, w.kb)
		}
		if r.ExtendedEnd != w.extended {
			t.Errorf("build %d extended end = %q, want %q", r.Build, r.ExtendedEnd, w.extended)
		}
		if r.UpdateType != "B" {
			t.Errorf("build %d update type = %q, want B", r.Build, r.UpdateType)
		}
		if r.Released != "2026-08-11" {
			t.Errorf("build %d released = %q, want 2026-08-11", r.Build, r.Released)
		}
	}
}

func TestParseWindows11(t *testing.T) {
	releases, err := ParseReleaseHealth(load(t, "windows11-release-information.html"))
	if err != nil {
		t.Fatal(err)
	}

	r, err := LatestSecurityRelease(releases, 26100)
	if err != nil {
		t.Fatal(err)
	}
	if r.Revision != 9168 {
		t.Errorf("revision = %d, want 9168", r.Revision)
	}
	if r.KB != "KB5121003" {
		t.Errorf("KB = %q, want KB5121003", r.KB)
	}
	if r.MainstreamEnd != "2029-10-09" {
		t.Errorf("mainstream end = %q, want 2029-10-09", r.MainstreamEnd)
	}
	if r.ExtendedEnd != "2034-10-10" {
		t.Errorf("extended end = %q, want 2034-10-10", r.ExtendedEnd)
	}
	// The version cell carries a footnote marker, so "24H2" arrives as "24H21".
	if r.Version != "24H2" {
		t.Errorf("version = %q, want 24H2 with the footnote marker stripped", r.Version)
	}
}

// TestRefusesPreviewBuilds is the guard that matters most in this file. Preview
// and Patch Tuesday rows differ by one letter, and taking the wrong one ships a
// preview build on every disc the tool produces.
func TestRefusesPreviewBuilds(t *testing.T) {
	preview := []Release{{Build: 26100, Revision: 8973, KB: "KB5101684", UpdateType: "D"}}
	if _, err := LatestSecurityRelease(preview, 26100); err == nil {
		t.Fatal("a type D preview must be refused, not published")
	}

	noKB := []Release{{Build: 26100, Revision: 9168, UpdateType: "B"}}
	if _, err := LatestSecurityRelease(noKB, 26100); err == nil {
		t.Error("a row with no KB must be refused; there is nothing to download")
	}

	if _, err := LatestSecurityRelease(nil, 26100); err == nil {
		t.Error("an absent build must be refused rather than returning a zero Release")
	}
}

// TestRejectsAChangedPage pins the failure mode. A page that no longer carries
// the table must produce an error naming that, not an empty result that reads
// as "no updates this month".
func TestRejectsAChangedPage(t *testing.T) {
	if _, err := ParseReleaseHealth("<html><body>nothing here</body></html>"); err == nil {
		t.Fatal("a page without the LTSC table must be an error, not an empty slice")
	}
}
