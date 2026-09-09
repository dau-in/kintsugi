package catgen

import (
	"strings"
	"testing"
)

// TestSelectDisambiguatesSharedKB is the reason Criteria has three fields.
//
// KB5121003 is published for Windows 11 24H2 and 25H2 alike, in x64 and arm64,
// so a search by KB returns four rows. Every one of them is a genuine Microsoft
// package that installs cleanly; picking the 25H2 row for 26100 media produces
// a disc that is wrong in a way no hash or signature check can detect.
func TestSelectDisambiguatesSharedKB(t *testing.T) {
	results := ParseSearch(load(t, "search-kb5121003.html"))
	if len(results) != 4 {
		t.Fatalf("parsed %d rows, want 4", len(results))
	}

	got, err := Select(results, Criteria{Arch: "x64", VersionLabel: "24H2", Build: 26100})
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdateID != "84d8dd32-6250-435c-8884-133c1daa4464" {
		t.Errorf("update id = %s, want the 24H2 x64 row", got.UpdateID)
	}

	// The neighbouring rows must be reachable too, or the matcher is simply
	// biased rather than precise.
	other, err := Select(results, Criteria{Arch: "x64", VersionLabel: "25H2", Build: 26200})
	if err != nil {
		t.Fatal(err)
	}
	if other.UpdateID == got.UpdateID {
		t.Error("25H2 and 24H2 resolved to the same row")
	}

	// arm64 must not be confused with x64 by substring.
	arm, err := Select(results, Criteria{Arch: "arm64", VersionLabel: "24H2", Build: 26100})
	if err != nil {
		t.Fatal(err)
	}
	if arm.UpdateID == got.UpdateID {
		t.Error("arm64 resolved to the x64 row")
	}
}

// TestSelectMatchesTitlesWithoutABuild covers the .NET rows, which name the
// Windows version but carry no build number at all.
func TestSelectMatchesTitlesWithoutABuild(t *testing.T) {
	results := ParseSearch(load(t, "search-kb5120710.html"))
	if len(results) != 2 {
		t.Fatalf("parsed %d rows, want 2", len(results))
	}

	got, err := Select(results, Criteria{Arch: "x64", VersionLabel: "24H2", Build: 26100})
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdateID != "f65108fc-7aee-48ec-b11c-eadc63c74275" {
		t.Errorf("update id = %s, want the .NET x64 row", got.UpdateID)
	}
}

// TestSelectRefusesAmbiguity pins the failure rather than the success. Silently
// taking the first of several matches is how the wrong package ships.
func TestSelectRefusesAmbiguity(t *testing.T) {
	ambiguous := []SearchResult{
		{UpdateID: "a", Title: "2026-08 Cumulative Update for Windows 11, version 24H2 for x64-based Systems (KB1) (26100.1)"},
		{UpdateID: "b", Title: "2026-08 Cumulative Update for Windows 11, version 24H2 for x64-based Systems (KB1) (26100.1)"},
	}
	if _, err := Select(ambiguous, Criteria{Arch: "x64", VersionLabel: "24H2", Build: 26100}); err == nil {
		t.Error("two identical matches must be refused, not resolved by position")
	}

	if _, err := Select(nil, Criteria{Arch: "x64", VersionLabel: "24H2"}); err == nil {
		t.Error("no matches must be an error")
	}

	if _, err := Select(ambiguous, Criteria{Arch: "x64"}); err == nil {
		t.Error("a missing version label must be refused: it is what separates 24H2 from 25H2")
	}
}

// TestFileForKBSkipsTheCheckpoint is the case that would have shipped a
// checkpoint as a cumulative update. The row below is the real September 2026
// response for Windows 11 24H2: two files, the checkpoint listed first.
func TestFileForKBSkipsTheCheckpoint(t *testing.T) {
	files := []File{
		{Name: "windows11.0-kb5043080-x64_953449672073f8fb99badb4cc6d5d7849b9c83e8.msu"},
		{Name: "windows11.0-kb5124008-x64_81e42f50fdb7af8d15eefc23aa51cf3e23215bdc.msu"},
	}

	got, companions, ok := FileForKB(files, "KB5124008")
	if !ok {
		t.Fatal("the cumulative update must be found by the KB in its own name")
	}
	if !strings.Contains(got.Name, "kb5124008") {
		t.Errorf("selected %q, want the KB5124008 file", got.Name)
	}
	if got.Name == files[0].Name {
		t.Error("selected by position rather than by KB: files[0] is the checkpoint")
	}
	if len(companions) != 1 || !strings.Contains(companions[0].Name, "kb5043080") {
		t.Errorf("companions = %v, want the checkpoint alone", companions)
	}

	if _, _, ok := FileForKB(files, "KB9999999"); ok {
		t.Error("a KB absent from every filename must not match")
	}
}

func TestParseDownloadDialog(t *testing.T) {
	files, err := ParseDownloadDialog(load(t, "downloaddialog-kb5120710.html"))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 1 {
		t.Fatalf("parsed %d files, want 1", len(files))
	}

	f := files[0]
	if f.SHA1 != "7f3b344bcc1a63b22088d5ef0a3b942028d3c5ae" {
		t.Errorf("sha1 = %q", f.SHA1)
	}
	if f.SHA256 != "154e6d4c4e9f5d0ece12285d1d27705a74983a56fc911df4d3b0976752a500db" {
		t.Errorf("sha256 = %q", f.SHA256)
	}
	if f.Name != "windows11.0-kb5120710-x64-ndp481_7f3b344bcc1a63b22088d5ef0a3b942028d3c5ae.msu" {
		t.Errorf("name = %q", f.Name)
	}

	// The digest read from the markup and the one Microsoft put in the filename
	// must agree. They are independent renderings of the same value, so a
	// mismatch means the row was misparsed.
	if !FilenameCarriesSHA1(f) {
		t.Error("the filename suffix does not match the parsed SHA1")
	}
}

// TestParseDownloadDialogRejectsEmpty pins that a changed page fails loudly
// rather than yielding a package with no URL.
func TestParseDownloadDialogRejectsEmpty(t *testing.T) {
	if _, err := ParseDownloadDialog("<html>nothing</html>"); err == nil {
		t.Fatal("a page with no download information must be an error")
	}
}

// TestSelectSeparatesClientFromServer covers the older Server naming, which
// carries no client version label.
func TestSelectSeparatesClientFromServer(t *testing.T) {
	results := ParseSearch(load(t, "search-kb5120418.html"))

	var server bool
	for _, r := range results {
		if strings.Contains(r.Title, "Windows Server 2016") {
			server = true
		}
	}
	if !server {
		t.Fatal("the fixture is supposed to contain a Windows Server row; recapture it")
	}

	got, err := Select(results, Criteria{Arch: "x64", VersionLabel: "1607", Build: 14393})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got.Title, "Server") {
		t.Errorf("selected the Server row: %q", got.Title)
	}
}

// TestSelectIgnoresLocalisedTitles covers a duplicate that cannot be pinned in
// a fixture: the catalog returns the same updateIDs with titles in different
// languages between requests. Two searches for KB5120249 minutes apart returned
// Turkish rows and then none, so the row below is transcribed from the observed
// response rather than captured.
//
// Without the language filter, every Windows 10 lookup ties against its own
// translation and is refused — correct, and permanently unusable.
func TestSelectIgnoresLocalisedTitles(t *testing.T) {
	mixed := []SearchResult{
		{UpdateID: "en", Title: "2026-08 Cumulative Update for Windows 10 Version 21H2 for x64-based Systems (KB5120249)"},
		{UpdateID: "tr", Title: "2026-x64 tabanlı Sistemler için Windows 10 Version 21H2 08 Toplu Güncelleştirmesi (KB5120249)"},
	}

	got, err := Select(mixed, Criteria{Arch: "x64", VersionLabel: "21H2", Build: 19044})
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdateID != "en" {
		t.Errorf("selected %q, want the English row", got.UpdateID)
	}
}

// TestSelectSeparatesDynamicFromCumulative is the ambiguity that survives every
// other filter, and the one that shipped correctly only by luck.
//
// KB5120249 is published for x64 21H2 twice: "Cumulative Update", a .msu, and
// "Dynamic Cumulative Update", a .cab. Both are that month's update for build
// 19044. Only the .msu is what the pipeline applies, and nothing outside the
// title says which is which — the packaging appears only after the download
// dialog is fetched.
func TestSelectSeparatesDynamicFromCumulative(t *testing.T) {
	results := ParseSearch(load(t, "search-kb5120249.html"))

	// Without the exclusion the two tie, which must be refused rather than
	// resolved by position.
	if _, err := Select(results, Criteria{Arch: "x64", VersionLabel: "21H2", Build: 19044}); err == nil {
		t.Fatal("Dynamic and plain Cumulative Update must tie, not silently resolve")
	}

	got, err := Select(results, Criteria{
		Arch: "x64", VersionLabel: "21H2", Build: 19044,
		ExcludeTitle: []string{"Dynamic"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.UpdateID != "73800bd8-4d85-415b-b38b-601e36cc7bae" {
		t.Errorf("update id = %s, want the .msu row the pipeline applies", got.UpdateID)
	}
}

// TestSelectRejectsServerSharingAVersionLabel is the ambiguity the generator
// found on its first live run, and the reason the Server filter is explicit
// rather than incidental.
//
// KB5043080 is published as "Windows 11 Version 24H2" and as "Microsoft server
// operating system version 24H2". Both are x64, both carry the version label,
// and the older "Windows Server 2016" naming had fallen out only because it
// named no client version — which made the problem look solved.
func TestSelectRejectsServerSharingAVersionLabel(t *testing.T) {
	results := ParseSearch(load(t, "search-kb5043080.html"))

	var server bool
	for _, r := range results {
		if strings.Contains(r.Title, "server operating system") {
			server = true
		}
	}
	if !server {
		t.Fatal("the fixture is supposed to contain a server row; recapture it")
	}

	got, err := Select(results, Criteria{Arch: "x64", VersionLabel: "24H2", Build: 26100})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got.Title, "Windows 11") {
		t.Errorf("selected %q, want the Windows 11 client row", got.Title)
	}
}
