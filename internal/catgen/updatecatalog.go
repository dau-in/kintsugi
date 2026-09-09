package catgen

import (
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// SearchResult is one row of an Update Catalog search.
type SearchResult struct {
	// UpdateID is what DownloadDialog.aspx is queried with.
	UpdateID string

	// Title is the row as displayed, which is the only place the architecture,
	// the Windows version and often the resulting build appear.
	Title string
}

// Criteria narrows a search to exactly one row.
//
// All of it is needed, and the reason is KB5121003: that one KB number covers
// Windows 11 24H2 *and* 25H2, in x64 and arm64, so the search returns four rows
// that differ only inside the title text. Matching on architecture alone would
// pick a 26200 package for 26100 media half the time, and the result would
// install and be wrong.
type Criteria struct {
	// Arch is "x64", "x86" or "arm64".
	Arch string

	// VersionLabel is Microsoft's release label, "24H2" or "21H2". Required,
	// because .NET rows carry no build number at all and this is the only thing
	// separating them.
	VersionLabel string

	// Build is the OS build the package must produce, 26100. Optional: it is
	// checked when the title carries one, and titles that omit it are matched
	// on VersionLabel alone.
	Build int

	// ExcludeTitle rejects rows containing any of these substrings.
	//
	// It exists for a distinction the title is the only place to see. KB5120249
	// is published twice for the same architecture and version: as
	// "Cumulative Update", a .msu, and as "Dynamic Cumulative Update", a .cab.
	// Both are that month's update for build 19044 and they are not
	// interchangeable — the .msu is what Add-WindowsPackage takes, and the
	// packaging is invisible until the download dialog is fetched. Passing
	// "Dynamic" here resolves it before a request is spent finding out.
	ExcludeTitle []string
}

var (
	// English rows open with the release month and a space: "2026-08 Cumulative".
	englishTitle = regexp.MustCompile(`^20\d{2}-\d{2}\s`)

	// Both namings Microsoft has used for server releases.
	serverProduct = regexp.MustCompile(`(?i)Windows Server|server operating system`)

	resultRow = regexp.MustCompile(`onclick='goToDetails\("([0-9a-fA-F-]{36})"\);'[^>]*>\s*([^<]+?)\s*</a>`)

	// Titles put the build in trailing parentheses: "(KB5121003) (26100.9168)".
	titleBuild = regexp.MustCompile(`\((\d{5})\.(\d+)\)`)

	dlURL      = regexp.MustCompile(`files\[(\d+)\]\.url\s*=\s*'([^']+)'`)
	dlDigest   = regexp.MustCompile(`files\[(\d+)\]\.digest\s*=\s*'([^']*)'`)
	dlSHA256   = regexp.MustCompile(`files\[(\d+)\]\.sha256\s*=\s*'([^']*)'`)
	dlFileName = regexp.MustCompile(`files\[(\d+)\]\.fileName\s*=\s*'([^']+)'`)
)

// ParseSearch extracts every result row from a Search.aspx page.
func ParseSearch(page string) []SearchResult {
	var out []SearchResult
	for _, m := range resultRow.FindAllStringSubmatch(page, -1) {
		out = append(out, SearchResult{UpdateID: m[1], Title: m[2]})
	}
	return out
}

// Select narrows results to the single row matching the criteria.
//
// It returns an error when the match is not unique, listing what it saw. An
// ambiguous match is the failure mode worth being loud about: every candidate
// is a real Microsoft package that installs cleanly, so picking wrongly
// produces media that is broken in a way no verification downstream can catch.
func Select(results []SearchResult, want Criteria) (SearchResult, error) {
	if want.Arch == "" || want.VersionLabel == "" {
		return SearchResult{}, fmt.Errorf("architecture and version label are both required to identify a row unambiguously")
	}

	archPattern, err := regexp.Compile(`\b` + regexp.QuoteMeta(want.Arch) + `\b`)
	if err != nil {
		return SearchResult{}, fmt.Errorf("architecture %q: %w", want.Arch, err)
	}
	versionPattern := regexp.MustCompile(`(?i)version\s+` + regexp.QuoteMeta(want.VersionLabel) + `\b`)

	var matched []SearchResult
	for _, r := range results {
		// The catalog serves localised duplicates of the same update alongside
		// the English rows. Searching KB5120249 returns, among others,
		// "2026-x64 tabanlı Sistemler için Windows 10 Version 21H2 08 Toplu
		// Güncelleştirmesi", which carries the same version label and the same
		// architecture and would tie with the English row forever.
		//
		// English titles begin with the release month as "YYYY-MM ". The
		// localised ones interpolate, so the month is followed by the
		// architecture instead of a space. That is the discriminator.
		if !englishTitle.MatchString(r.Title) {
			continue
		}
		// Server editions share KB numbers with the client ones, and the
		// current naming shares the version label too: KB5043080 is published
		// as both "Windows 11 Version 24H2" and "Microsoft server operating
		// system version 24H2". The older "Windows Server 2016" naming carried
		// no client version label and fell out on its own, which made this look
		// solved when it was not.
		//
		// This project services client Windows only, so server rows are
		// rejected outright rather than left for a caller to remember.
		if serverProduct.MatchString(r.Title) {
			continue
		}
		if !archPattern.MatchString(r.Title) || !versionPattern.MatchString(r.Title) {
			continue
		}
		if slices.ContainsFunc(want.ExcludeTitle, func(s string) bool {
			return strings.Contains(r.Title, s)
		}) {
			continue
		}
		// When the title states a build, it must be the one asked for. Titles
		// that omit it — the .NET rows do — are already narrowed by the version
		// label above.
		if want.Build != 0 {
			if b := titleBuild.FindStringSubmatch(r.Title); b != nil {
				if got, _ := strconv.Atoi(b[1]); got != want.Build {
					continue
				}
			}
		}
		matched = append(matched, r)
	}

	switch len(matched) {
	case 1:
		return matched[0], nil
	case 0:
		return SearchResult{}, fmt.Errorf("no row for %s/%s (build %d) among %d results",
			want.VersionLabel, want.Arch, want.Build, len(results))
	default:
		var titles []string
		for _, m := range matched {
			titles = append(titles, m.Title)
		}
		return SearchResult{}, fmt.Errorf("%d rows match %s/%s (build %d), which is not enough to choose safely:\n  %s",
			len(matched), want.VersionLabel, want.Arch, want.Build, strings.Join(titles, "\n  "))
	}
}

// FileForKB picks the file a KB names out of a row that may carry several, and
// returns the rest as companions.
//
// One catalog row is not one file. The September 2026 row for Windows 11 24H2
// ships the checkpoint KB5043080 — byte for byte the one published in 2024 —
// beside the cumulative update itself, which is why staging both in one folder
// is what DISM expects. Selecting by position would take the checkpoint, and a
// checkpoint applied as though it were a cumulative update fails with
// 0x80070228.
//
// Matching is on the KB appearing in the file's own name, which Microsoft's
// naming guarantees and which no ordering does.
func FileForKB(files []File, kb string) (match File, companions []File, ok bool) {
	want := strings.ToLower(kb)
	for _, f := range files {
		if strings.Contains(strings.ToLower(f.Name), want) {
			match, ok = f, true
			continue
		}
		companions = append(companions, f)
	}
	return match, companions, ok
}

// File is one downloadable file behind an update.
type File struct {
	Name string
	URL  string

	// SHA1 is always published. SHA256 is not: verified against the live
	// catalog, it is present for Windows 11 packages and blank for every
	// Windows 10 one, which is why the catalog schema treats it as optional
	// rather than assuming it.
	SHA1   string
	SHA256 string
}

// ParseDownloadDialog extracts the files behind one update.
//
// The response is a page of JavaScript rather than an API, so the assignments
// are read directly. Digests arrive base64-encoded and are converted to the hex
// the rest of the project uses.
func ParseDownloadDialog(page string) ([]File, error) {
	byIndex := map[int]*File{}
	at := func(idx string) *File {
		n, _ := strconv.Atoi(idx)
		if byIndex[n] == nil {
			byIndex[n] = &File{}
		}
		return byIndex[n]
	}

	for _, m := range dlURL.FindAllStringSubmatch(page, -1) {
		at(m[1]).URL = m[2]
	}
	for _, m := range dlFileName.FindAllStringSubmatch(page, -1) {
		at(m[1]).Name = m[2]
	}
	for _, m := range dlDigest.FindAllStringSubmatch(page, -1) {
		h, err := decodeDigest(m[2])
		if err != nil {
			return nil, fmt.Errorf("file %s digest: %w", m[1], err)
		}
		at(m[1]).SHA1 = h
	}
	for _, m := range dlSHA256.FindAllStringSubmatch(page, -1) {
		h, err := decodeDigest(m[2])
		if err != nil {
			return nil, fmt.Errorf("file %s sha256: %w", m[1], err)
		}
		at(m[1]).SHA256 = h
	}

	if len(byIndex) == 0 {
		return nil, fmt.Errorf("no files in the download dialog: its markup has changed")
	}

	out := make([]File, 0, len(byIndex))
	for i := range len(byIndex) {
		f := byIndex[i]
		if f == nil || f.URL == "" || f.Name == "" {
			return nil, fmt.Errorf("file %d is incomplete", i)
		}
		if f.SHA1 == "" && f.SHA256 == "" {
			return nil, fmt.Errorf("file %q has no digest: it could not be verified", f.Name)
		}
		out = append(out, *f)
	}
	return out, nil
}

func decodeDigest(b64 string) (string, error) {
	if b64 == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

// FilenameCarriesSHA1 reports whether a file's name ends in its own SHA1.
//
// Microsoft names these files with the hex digest as a suffix, so this is a
// free check that the row was parsed correctly: if the digest read out of the
// markup and the one in the name disagree, something was misread, and that is
// worth knowing before gigabytes move.
func FilenameCarriesSHA1(f File) bool {
	if f.SHA1 == "" {
		return false
	}
	name := strings.TrimSuffix(strings.TrimSuffix(f.Name, ".msu"), ".cab")
	return strings.HasSuffix(strings.ToLower(name), strings.ToLower(f.SHA1))
}
