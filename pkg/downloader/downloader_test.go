package downloader

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dau-in/kintsugi/pkg/catalog"
)

// payload stands in for an update package. The tests never touch the network:
// downloads of several gigabytes are not something a test suite should do, and
// the logic under test is identical either way.
var payload = []byte(strings.Repeat("kintsugi", 4096))

func hashes(b []byte) (sha1hex, sha256hex string) {
	s1 := sha1.Sum(b)
	s2 := sha256.Sum256(b)
	return hex.EncodeToString(s1[:]), hex.EncodeToString(s2[:])
}

func serve(t *testing.T, body []byte, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if status != http.StatusOK {
			w.WriteHeader(status)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func testPackage(url string, body []byte) catalog.Package {
	s1, s2 := hashes(body)
	return catalog.Package{
		Kind:       catalog.KindLCU,
		ApplyOrder: 1,
		Filename:   "windows11.0-kb5121003-x64.msu",
		URL:        url,
		SHA1:       s1,
		SHA256:     s2,
		SizeBytes:  int64(len(body)),
		Targets:    []string{"install"},
		Populated:  true,
	}
}

func TestDownloadVerifies(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	path, err := Download(context.Background(), testPackage(srv.URL, payload), Options{Dir: dir})
	if err != nil {
		t.Fatalf("download of a well-formed package must succeed: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Error("downloaded content does not match what was served")
	}
	if filepath.Base(path) != "windows11.0-kb5121003-x64.msu" {
		t.Errorf("saved as %s, want the catalog filename", filepath.Base(path))
	}
}

func TestRejectsWrongHash(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	pkg := testPackage(srv.URL, payload)
	pkg.SHA256 = strings.Repeat("00", 32)

	_, err := Download(context.Background(), pkg, Options{Dir: dir})
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("expected a hash mismatch, got: %v", err)
	}
	assertDirEmpty(t, dir)
}

func TestRejectsWrongSize(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	pkg := testPackage(srv.URL, payload)
	pkg.SizeBytes = int64(len(payload)) + 1

	_, err := Download(context.Background(), pkg, Options{Dir: dir})
	if !errors.Is(err, ErrHashMismatch) {
		t.Fatalf("expected a size mismatch, got: %v", err)
	}
	assertDirEmpty(t, dir)
}

// TestSHA256OptionalWhenAbsent covers the Windows 10 editions, where the
// catalog publishes no SHA256 and SHA1 alone must be enough.
func TestSHA256OptionalWhenAbsent(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	pkg := testPackage(srv.URL, payload)
	pkg.SHA256 = ""

	if _, err := Download(context.Background(), pkg, Options{Dir: dir}); err != nil {
		t.Fatalf("a package with only SHA1 must still download: %v", err)
	}
}

func TestRefusesUnverifiablePackage(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	pkg := testPackage(srv.URL, payload)
	pkg.SHA1 = ""
	pkg.SHA256 = ""

	if _, err := Download(context.Background(), pkg, Options{Dir: dir}); err == nil {
		t.Fatal("a package with no hash at all must be refused before any bytes are fetched")
	}
}

func TestRefusesUnpopulatedPackage(t *testing.T) {
	pkg := catalog.Package{Kind: catalog.KindSSU, Populated: false}
	if _, err := Download(context.Background(), pkg, Options{Dir: t.TempDir()}); err == nil {
		t.Fatal("an unpopulated placeholder must never be downloaded")
	}
}

func TestServerErrorLeavesNothingBehind(t *testing.T) {
	srv := serve(t, nil, http.StatusNotFound)
	dir := t.TempDir()

	if _, err := Download(context.Background(), testPackage(srv.URL, payload), Options{Dir: dir}); err == nil {
		t.Fatal("a 404 must be an error")
	}
	assertDirEmpty(t, dir)
}

func TestCancellationLeavesNothingBehind(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Download(ctx, testPackage(srv.URL, payload), Options{Dir: dir}); err == nil {
		t.Fatal("a cancelled download must return an error")
	}
	assertDirEmpty(t, dir)
}

func TestProgressReported(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	var last Progress
	var calls int
	_, err := Download(context.Background(), testPackage(srv.URL, payload), Options{
		Dir: dir,
		OnProgress: func(p Progress) {
			calls++
			last = p
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	if calls == 0 {
		t.Fatal("progress must be reported at least once, at completion")
	}
	if last.Downloaded != int64(len(payload)) {
		t.Errorf("final progress = %d bytes, want %d", last.Downloaded, len(payload))
	}
	if last.Percent() != 100 {
		t.Errorf("final progress = %.1f%%, want 100%%", last.Percent())
	}
}

func TestPercentUnknownTotal(t *testing.T) {
	p := Progress{Downloaded: 500, Total: 0}
	if p.Percent() != 0 {
		t.Errorf("percent with unknown total = %v, want 0", p.Percent())
	}
}

// assertDirEmpty verifies no partial file survived a failure. A leftover
// .partial file that a later run treated as complete would defeat every other
// check in this package.
func assertDirEmpty(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Errorf("failed download left files behind: %v", names)
	}
}
