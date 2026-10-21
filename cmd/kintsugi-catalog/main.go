// Command kintsugi-catalog resolves what the catalog should say, from
// Microsoft's own published data.
//
// This is maintainer tooling. It runs in CI and never on a user's machine,
// which is the whole reason scraping is acceptable here: when Microsoft changes
// a page, one of our jobs fails and nobody's install does.
//
// It deliberately reports rather than writes. Every field it resolves is
// checked against the committed catalog and the differences are printed, so a
// month's update is a reviewed diff instead of a file that changed itself. The
// cost of being wrong here is a two-and-a-half-hour build that produces the
// wrong disc, which is worth a human glance.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/dau-in/kintsugi/internal/catgen"
	"github.com/dau-in/kintsugi/pkg/catalog"
)

const (
	win10ReleaseHealth = "https://learn.microsoft.com/en-us/windows/release-health/release-information"
	win11ReleaseHealth = "https://learn.microsoft.com/en-us/windows/release-health/windows11-release-information"
	catalogSearch      = "https://www.catalog.update.microsoft.com/Search.aspx"
	catalogDownload    = "https://www.catalog.update.microsoft.com/DownloadDialog.aspx"
)

func main() {
	var (
		catalogPath = flag.String("catalog", "docs/catalog.example.json", "catalog to check against")
		timeout     = flag.Duration("timeout", 2*time.Minute, "per-request timeout")
		write       = flag.String("write", "", "write a proposed catalog to this path as well as reporting")
	)
	flag.Parse()

	if err := run(*catalogPath, *timeout, *write); err != nil {
		fmt.Fprintf(os.Stderr, "\nfailed: %v\n", err)
		os.Exit(1)
	}
}

func run(catalogPath string, timeout time.Duration, writePath string) error {
	c, err := catalog.Load(catalogPath)
	if err != nil {
		return err
	}

	client := &http.Client{Timeout: timeout}
	ctx := context.Background()

	// Both release-health pages are fetched once and shared across editions,
	// since one page covers every Windows 10 build we service.
	pages := map[int]string{}
	for major, addr := range map[int]string{10: win10ReleaseHealth, 11: win11ReleaseHealth} {
		body, err := get(ctx, client, addr)
		if err != nil {
			return fmt.Errorf("release health for Windows %d: %w", major, err)
		}
		pages[major] = body
	}

	var drift, stale int
	for i, e := range c.Editions {
		if e.IsFrozen() {
			fmt.Printf("%-16s frozen, skipped\n", e.ID)
			continue
		}

		releases, err := catgen.ParseReleaseHealth(pages[e.MajorVersion])
		if err != nil {
			return fmt.Errorf("%s: %w", e.ID, err)
		}

		latest, err := catgen.LatestSecurityRelease(releases, e.Build)
		if err != nil {
			// An edition that has dropped off the table, or whose newest row is
			// a preview, is reported rather than fatal: the other editions
			// still have useful answers.
			fmt.Printf("%-16s %v\n", e.ID, err)
			drift++
			continue
		}

		fmt.Printf("%-16s %d.%d  %s  %s %s\n", e.ID, latest.Build, latest.Revision, latest.KB, latest.Released, latest.UpdateType)
		drift += reportDrift(e, latest)
		drift += verifyPackages(ctx, client, e, latest)

		if writePath != "" {
			if err := applyRelease(ctx, client, &c.Editions[i], latest); err != nil {
				fmt.Printf("  %-14s %v\n", "not updated", err)
				stale++
			}
		}
	}

	if writePath != "" {
		if err := writeCatalog(c, writePath); err != nil {
			return err
		}
		fmt.Printf("\nproposed catalog written to %s\n", writePath)
		if stale > 0 {
			fmt.Printf("%d edition(s) could not be updated and kept their existing values\n", stale)
		}
		fmt.Println("Review the diff before committing: this refreshes the cumulative update and the")
		fmt.Println("servicing block only. Every other package has its own release cadence, and the")
		fmt.Println("release-health table names none of them.")
	}

	if drift == 0 {
		fmt.Println("\nthe catalog matches what Microsoft publishes")
		return nil
	}
	fmt.Printf("\n%d field(s) differ from what Microsoft publishes\n", drift)
	return nil
}

// applyRelease updates one edition in place to the release Microsoft publishes.
//
// It changes the servicing block and the cumulative update package, and nothing
// else. That is not a shortcut: the release-health table names the cumulative
// update and no other package, so the servicing stack, the Dynamic Updates and
// the .NET update have release cadences this function cannot see. Rewriting
// them from a guess would be worse than leaving them for a human who can tell
// that they are stale.
func applyRelease(ctx context.Context, client *http.Client, e *catalog.Edition, latest catgen.Release) error {
	label := versionLabel(latest.Version)
	if label == "" {
		return fmt.Errorf("no version label in %q", latest.Version)
	}

	// Every architecture carries its own cumulative update under the same KB,
	// so each one is resolved against its own catalog row.
	var updated bool
	for i := range e.Packages {
		lcu := &e.Packages[i]
		if lcu.Kind != catalog.KindLCU {
			continue
		}
		rowID, err := applyLCU(ctx, client, lcu, latest, label, e.Build)
		if err != nil {
			return fmt.Errorf("%s: %w", lcu.Arch, err)
		}
		// The servicing block names one row, and x64 is the one every
		// edition has.
		if lcu.Arch == "x64" {
			e.Servicing.UpdateID = rowID
		}
		updated = true
	}
	if !updated {
		return fmt.Errorf("edition declares no cumulative update to update")
	}

	rev := latest.Revision
	e.Servicing.Revision = &rev
	e.Servicing.KB = latest.KB
	e.Servicing.Released = latest.Released

	// Support dates come from the same row and cost nothing to carry across.
	applySupport(e, "non-iot", latest.MainstreamEnd)
	applySupport(e, "iot", latest.ExtendedEnd)
	return nil
}

// applyLCU points one cumulative update package at the release, returning the
// Update Catalog row it was resolved from.
func applyLCU(ctx context.Context, client *http.Client, lcu *catalog.Package, latest catgen.Release, label string, build int) (string, error) {
	row, files, err := resolve(ctx, client, latest.KB, catgen.Criteria{
		Arch: lcu.Arch, VersionLabel: label, Build: build,
		ExcludeTitle: []string{"Dynamic"},
	})
	if err != nil {
		return "", err
	}
	// One catalog row can carry more than one file, and on Windows 11 it
	// normally does: the September 26100 row ships the checkpoint
	// (KB5043080, byte-identical to the one published in 2024) beside the
	// cumulative update itself. That is why staging them in a single folder
	// works — Microsoft publishes them together.
	//
	// So the file is chosen by the KB in its own name rather than by position.
	// Taking files[0] would have picked the checkpoint here, and a checkpoint
	// applied as a cumulative update fails with 0x80070228.
	f, companions, ok := catgen.FileForKB(files, latest.KB)
	if !ok {
		return "", fmt.Errorf("%s resolved to %d file(s), none of them named for that KB", latest.KB, len(files))
	}
	if !catgen.FilenameCarriesSHA1(f) {
		return "", fmt.Errorf("%s: the published digest does not match the filename suffix", latest.KB)
	}
	for _, c := range companions {
		fmt.Printf("  %-14s companion published in the same row: %s\n", latest.KB, c.Name)
	}

	lcu.KB = latest.KB
	lcu.Filename = f.Name
	lcu.URL = f.URL
	lcu.SHA1 = f.SHA1
	lcu.SHA256 = f.SHA256
	lcu.UpdateID = row.UpdateID
	lcu.SizeBytes = contentLength(ctx, client, f.URL)
	return row.UpdateID, nil
}

func applySupport(e *catalog.Edition, sku, published string) {
	s, ok := e.SKUs[sku]
	if !ok {
		return
	}
	date, _, _ := strings.Cut(published, " ")
	if len(date) != len("2006-01-02") {
		return
	}
	s.SupportEnds = &date
	e.SKUs[sku] = s
}

// contentLength asks the server how big a file is rather than trusting the
// catalog's Size column, which reports the sum of every file in the update and
// is therefore wrong for any update that ships more than one.
func contentLength(ctx context.Context, client *http.Client, addr string) int64 {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, addr, nil)
	if err != nil {
		return 0
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	if resp.ContentLength > 0 {
		return resp.ContentLength
	}
	return 0
}

// writeCatalog serialises the proposal, refusing to emit anything the loader
// would reject. A generator that can produce an invalid catalog is a generator
// that will, on the month nobody is watching.
func writeCatalog(c *catalog.Catalog, path string) error {
	c.GeneratedAt = time.Now().UTC()
	c.Generator = "kintsugi-catalog"

	if err := c.Validate(); err != nil {
		return fmt.Errorf("the proposed catalog does not validate, so it was not written: %w", err)
	}

	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, append(data, '\n'), 0o644)
}

// reportDrift prints every field where the catalog and Microsoft disagree.
//
// A revision going backwards is called out separately because it is not drift
// but evidence of a broken read: revisions only ever increase, so a lower one
// means the wrong row was matched.
func reportDrift(e catalog.Edition, latest catgen.Release) int {
	var n int
	say := func(field string, have, want any) {
		fmt.Printf("  %-14s catalog %v, Microsoft %v\n", field, have, want)
		n++
	}

	switch {
	case e.Servicing.Revision == nil:
		say("revision", "unset", latest.Revision)
	case *e.Servicing.Revision > latest.Revision:
		fmt.Printf("  %-14s catalog %d is NEWER than Microsoft's %d: the scrape matched the wrong row\n",
			"revision", *e.Servicing.Revision, latest.Revision)
		n++
	case *e.Servicing.Revision < latest.Revision:
		say("revision", *e.Servicing.Revision, latest.Revision)
	}

	if e.Servicing.KB != latest.KB {
		say("kb", e.Servicing.KB, latest.KB)
	}
	if e.Servicing.Released != latest.Released {
		say("released", e.Servicing.Released, latest.Released)
	}

	// Mainstream is the Enterprise window and extended the IoT one, which
	// Microsoft states outright on the Windows 10 page by annotating the
	// extended date "(IoT Enterprise only)".
	compareSupport(e, "non-iot", latest.MainstreamEnd, say)
	compareSupport(e, "iot", latest.ExtendedEnd, say)
	return n
}

func compareSupport(e catalog.Edition, sku, published string, say func(string, any, any)) {
	s, ok := e.SKUs[sku]
	if !ok {
		return
	}
	// The table writes "2032-01-13 (IoT Enterprise only)" and "End of updates";
	// only a leading date is comparable.
	date, _, _ := strings.Cut(published, " ")
	if len(date) != len("2006-01-02") {
		return
	}
	switch {
	case s.SupportEnds == nil:
		say("support/"+sku, "unset", date)
	case *s.SupportEnds != date:
		say("support/"+sku, *s.SupportEnds, date)
	}
}

func get(ctx context.Context, client *http.Client, addr string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, addr, nil)
	if err != nil {
		return "", err
	}
	return do(client, req)
}

// verifyPackages re-resolves each of an edition's packages from the Update
// Catalog and reports anything the committed catalog disagrees with.
//
// It checks rather than rewrites, and it checks the filename first: that is the
// field carrying the SHA1, so a filename that still matches proves the row is
// the same file, and one that does not is the loudest possible signal that a
// lookup drifted onto a neighbouring package.
func verifyPackages(ctx context.Context, client *http.Client, e catalog.Edition, latest catgen.Release) int {
	label := versionLabel(latest.Version)
	if label == "" {
		fmt.Printf("  packages       skipped: no version label in %q\n", latest.Version)
		return 0
	}

	var n int
	for _, p := range e.Packages {
		want := catgen.Criteria{Arch: p.Arch, VersionLabel: label, Build: e.Build}
		// The plain cumulative update and its Dynamic Update twin share a KB
		// and an architecture; only the .msu is what gets applied.
		if p.Kind == catalog.KindLCU {
			want.ExcludeTitle = []string{"Dynamic"}
		}

		_, files, err := resolve(ctx, client, p.KB, want)
		if err != nil {
			// The criteria are printed with the failure: when a lookup stops
			// matching, the label derived from the release-health page is the
			// first thing worth seeing, and it is not otherwise visible.
			fmt.Printf("  %-14s [%s/%s build %d] %v\n", p.KB, want.VersionLabel, want.Arch, want.Build, err)
			n++
			continue
		}

		var found bool
		for _, f := range files {
			if f.Name != p.Filename {
				continue
			}
			found = true
			if !catgen.FilenameCarriesSHA1(f) {
				fmt.Printf("  %-14s the published digest does not match the filename suffix\n", p.KB)
				n++
			}
			if p.SHA256 != "" && f.SHA256 != "" && p.SHA256 != f.SHA256 {
				fmt.Printf("  %-14s sha256 catalog %s, Microsoft %s\n", p.KB, p.SHA256, f.SHA256)
				n++
			}
			if p.SHA1 != "" && f.SHA1 != "" && p.SHA1 != f.SHA1 {
				fmt.Printf("  %-14s sha1 catalog %s, Microsoft %s\n", p.KB, p.SHA1, f.SHA1)
				n++
			}
		}
		if !found {
			var names []string
			for _, f := range files {
				names = append(names, f.Name)
			}
			fmt.Printf("  %-14s catalog names %s, Microsoft now publishes %s\n",
				p.KB, p.Filename, strings.Join(names, ", "))
			n++
		}
	}
	return n
}

// versionLabel pulls Microsoft's release label out of the release-health
// version cell, which writes "2021 (21H2)" for Windows 10 and a bare "24H2" for
// Windows 11.
func versionLabel(version string) string {
	if m := versionInParens.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	if versionBare.MatchString(version) {
		return version
	}
	return ""
}

var (
	versionInParens = regexp.MustCompile(`\(([^)]+)\)`)
	versionBare     = regexp.MustCompile(`^\d+H\d$|^\d{4}$`)
)

// resolve finds the download for one update, applying the criteria that make
// the match unique. It lives here rather than in the package so the network
// shape stays in one place.
func resolve(ctx context.Context, client *http.Client, kb string, want catgen.Criteria) (catgen.SearchResult, []catgen.File, error) {
	// The search is retried because the Update Catalog is not deterministic: the
	// same query returns different sets of rows between requests, sometimes
	// localised, sometimes short of the English row entirely. Measured directly
	// — one run failed to resolve KB5120238 while the identical query before
	// and after it returned the row.
	//
	// Retrying is the honest fix rather than a workaround. The failure is "a
	// row that exists was not served this time", which is exactly what a second
	// attempt addresses. It is bounded at three: past that the row genuinely is
	// not there, and pretending otherwise would turn a real change in
	// Microsoft's publishing into an infinite wait.
	const attempts = 3

	var row catgen.SearchResult
	var lastErr error
	for attempt := range attempts {
		if attempt > 0 {
			select {
			case <-time.After(2 * time.Second):
			case <-ctx.Done():
				return catgen.SearchResult{}, nil, ctx.Err()
			}
		}

		body, err := get(ctx, client, catalogSearch+"?q="+url.QueryEscape(kb))
		if err != nil {
			lastErr = err
			continue
		}
		row, lastErr = catgen.Select(catgen.ParseSearch(body), want)
		if lastErr == nil {
			break
		}
	}
	if lastErr != nil {
		return catgen.SearchResult{}, nil, fmt.Errorf("search %s after %d attempts: %w", kb, attempts, lastErr)
	}

	form := url.Values{}
	form.Set("updateIDs", fmt.Sprintf(`[{"size":0,"languages":"","uidInfo":"%s","updateID":"%s"}]`, row.UpdateID, row.UpdateID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, catalogDownload, strings.NewReader(form.Encode()))
	if err != nil {
		return catgen.SearchResult{}, nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	page, err := do(client, req)
	if err != nil {
		return catgen.SearchResult{}, nil, fmt.Errorf("download dialog for %s: %w", kb, err)
	}
	files, err := catgen.ParseDownloadDialog(page)
	return row, files, err
}

func do(client *http.Client, req *http.Request) (string, error) {
	// The Update Catalog varies the language of result titles between requests
	// for the same updateIDs: two searches for KB5120249 minutes apart returned
	// Turkish rows and then none, and one run of this tool failed to find an
	// English row that was there before and after. Since the titles are the
	// only place the architecture and Windows version appear, that variation is
	// a correctness problem rather than cosmetic, so the language is asked for
	// explicitly instead of accepted as given.
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")

	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s: %s", req.URL, resp.Status)
	}
	// The pages are a few hundred kilobytes; the cap is there so a redirect to
	// something enormous cannot be read into memory unbounded.
	body, err := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if err != nil {
		return "", err
	}
	return string(body), nil
}
