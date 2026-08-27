// Package catgen builds catalog.json from Microsoft's own published data.
//
// It is maintainer-side code. It runs in CI, never on a user's machine, which
// is what lets it scrape at all: if Microsoft changes a page, one of our jobs
// fails and nobody's install does.
package catgen

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Release is one edition's current servicing state as Microsoft publishes it.
type Release struct {
	// Version is the label in the first column, "2021 (21H2)" or "24H2".
	Version string

	// Build and Revision are the two halves of "19044.7663".
	Build    int
	Revision int

	// KB identifies the update that produced Revision.
	KB string

	// Released is the revision date, ISO format.
	Released string

	// UpdateType is B for a Patch Tuesday security release, C or D for an
	// optional preview. Only B may reach the catalog: a preview build shipped
	// to everyone is not what anyone asked this tool for.
	UpdateType string

	// MainstreamEnd and ExtendedEnd are the support dates. For LTSC 2021 and
	// later, mainstream is the Enterprise window and extended is the IoT one;
	// Microsoft annotates that explicitly on the Windows 10 page. Either may be
	// "End of updates" rather than a date on an edition already past it.
	MainstreamEnd string
	ExtendedEnd   string
}

var (
	// The heading differs between the two pages — Windows 10 says LTSB/LTSC,
	// Windows 11 says LTSC — so the common part is what is matched.
	ltscHeading = regexp.MustCompile(`(?i)Enterprise and IoT Enterprise (?:LTSB/)?LTSC editions`)

	tableOpen       = regexp.MustCompile(`(?i)<table[^>]*>`)
	buildPattern    = regexp.MustCompile(`\b(\d{5})\.(\d+)\b`)
	kbPattern       = regexp.MustCompile(`help/(\d{7})`)
	typePattern     = regexp.MustCompile(`\b(20\d{2}-\d{2})\s+([BCD])\b`)
	isoDatePattern  = regexp.MustCompile(`\b(20\d{2}-\d{2}-\d{2})\b`)
	cellPattern     = regexp.MustCompile(`(?is)<td[^>]*>(.*?)</td>`)
	tagPattern      = regexp.MustCompile(`(?s)<[^>]+>`)
	whitespaceRun   = regexp.MustCompile(`\s+`)
	footnoteTrailer = regexp.MustCompile(`(\d+H\d)\d$`)
)

// ParseReleaseHealth extracts the LTSC rows from a release-health page.
//
// It reads the table titled "Enterprise and IoT Enterprise LTSC editions"
// rather than the general release history, because that table is already
// filtered to the editions this project services and carries the support dates
// in the same row.
func ParseReleaseHealth(page string) ([]Release, error) {
	loc := ltscHeading.FindStringIndex(page)
	if loc == nil {
		return nil, fmt.Errorf("no LTSC table on this page: the heading Microsoft uses has changed")
	}

	// The opening tag is matched rather than compared: the Windows 10 page
	// writes a bare <table> and the Windows 11 page writes
	// <table class="cells-centered">, and looking for the literal finds only
	// one of them.
	open := tableOpen.FindStringIndex(page[loc[1]:])
	if open == nil {
		return nil, fmt.Errorf("the LTSC heading is not followed by a table")
	}
	start := loc[1] + open[1]

	end := strings.Index(page[start:], "</table>")
	if end < 0 {
		return nil, fmt.Errorf("the LTSC table is not closed")
	}
	table := page[start : start+end]

	var out []Release
	for row := range strings.SplitSeq(table, "</tr>") {
		rel, ok := parseRow(row)
		if !ok {
			continue
		}
		out = append(out, rel)
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the LTSC table yielded no rows: its column layout has changed")
	}
	return out, nil
}

// parseRow reads one table row, reporting false for headers and anything that
// does not carry a build number.
func parseRow(row string) (Release, bool) {
	build := buildPattern.FindStringSubmatch(row)
	if build == nil {
		return Release{}, false
	}

	var cells []string
	for _, m := range cellPattern.FindAllStringSubmatch(row, -1) {
		cells = append(cells, text(m[1]))
	}
	if len(cells) < 3 {
		return Release{}, false
	}

	rel := Release{
		Version: footnoteTrailer.ReplaceAllString(cells[0], "$1"),
	}
	rel.Build, _ = strconv.Atoi(build[1])
	rel.Revision, _ = strconv.Atoi(build[2])

	if kb := kbPattern.FindStringSubmatch(row); kb != nil {
		rel.KB = "KB" + kb[1]
	}
	if t := typePattern.FindStringSubmatch(row); t != nil {
		rel.UpdateType = t[2]
	}

	// The support dates and the revision date are all ISO dates in the same
	// row, distinguished only by column. Reading them positionally from the end
	// is what keeps a renamed column from silently shifting them: the build is
	// always last, the revision date immediately before it.
	dates := isoDatePattern.FindAllString(row, -1)
	if n := len(dates); n > 0 {
		rel.Released = dates[n-1]
	}
	for i, c := range cells {
		switch {
		case strings.Contains(strings.ToLower(c), "mainstream"):
			continue
		case i == 3:
			rel.MainstreamEnd = c
		case i == 4:
			rel.ExtendedEnd = c
		}
	}
	return rel, true
}

// text strips markup and collapses whitespace, leaving what a reader would see
// in the cell.
func text(cell string) string {
	s := tagPattern.ReplaceAllString(cell, "")
	s = strings.ReplaceAll(s, "&nbsp;", " ")
	return strings.TrimSpace(whitespaceRun.ReplaceAllString(s, " "))
}

// LatestSecurityRelease returns the row for a build, refusing anything that is
// not a Patch Tuesday release.
//
// The refusal is the point. The release-health table lists optional previews
// (type C or D) and out-of-band updates beside the monthly security release,
// and they look identical apart from one letter. Taking the newest row rather
// than the newest B row would put a preview build on every disc this tool
// produces.
func LatestSecurityRelease(releases []Release, build int) (Release, error) {
	for _, r := range releases {
		if r.Build != build {
			continue
		}
		if r.UpdateType != "B" {
			return Release{}, fmt.Errorf("build %d's latest published update is type %q, not a Patch Tuesday release: refusing to ship a preview",
				build, r.UpdateType)
		}
		if r.KB == "" {
			return Release{}, fmt.Errorf("build %d has no KB in the release-health table", build)
		}
		return r, nil
	}
	return Release{}, fmt.Errorf("build %d is not in the LTSC table", build)
}
