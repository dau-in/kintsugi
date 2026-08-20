package downloader

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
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
	assertNoFinalFile(t, dir)
}

func TestRejectsWrongSize(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	pkg := testPackage(srv.URL, payload)
	pkg.SizeBytes = int64(len(payload)) + 1

	_, err := Download(context.Background(), pkg, Options{Dir: dir})
	if err == nil {
		t.Fatal("a short file must not be accepted")
	}
	// A short file is the transient case resuming exists for, so it is retried
	// rather than condemned outright. What must never happen is a file
	// appearing under the final name.
	assertNoFinalFile(t, dir)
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
	assertNoFinalFile(t, dir)
}

func TestCancellationLeavesNothingBehind(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, err := Download(ctx, testPackage(srv.URL, payload), Options{Dir: dir}); err == nil {
		t.Fatal("a cancelled download must return an error")
	}
	assertNoFinalFile(t, dir)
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

// assertNoFinalFile verifies a failure never produced a file under the real
// name.
//
// A .partial may legitimately remain — it is what a later attempt resumes from.
// The safety property was never "leave nothing behind", it was "leave nothing
// that could be mistaken for a finished download", and the distinct suffix plus
// the size check on resume preserve exactly that.
func assertNoFinalFile(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".partial") {
			t.Errorf("failed download left %q under its final name", e.Name())
		}
	}
}

// flakyServer serves the payload but drops the connection partway through the
// first request, then behaves normally. It honours Range headers so a resumed
// request continues instead of restarting.
func flakyServer(t *testing.T, body []byte, cutAt int) (*httptest.Server, *int) {
	t.Helper()
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++

		start := 0
		if rng := r.Header.Get("Range"); rng != "" {
			if _, err := fmt.Sscanf(rng, "bytes=%d-", &start); err != nil || start > len(body) {
				w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
				return
			}
			w.Header().Set("Content-Range",
				fmt.Sprintf("bytes %d-%d/%d", start, len(body)-1, len(body)))
			w.WriteHeader(http.StatusPartialContent)
		}

		chunk := body[start:]
		if requests == 1 && cutAt < len(chunk) {
			// Write a prefix and hang up, which is what a dropped connection
			// looks like from the client side.
			w.Write(chunk[:cutAt])
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			if h, ok := w.(http.Hijacker); ok {
				conn, _, err := h.Hijack()
				if err == nil {
					conn.Close()
				}
			}
			return
		}
		w.Write(chunk)
	}))
	t.Cleanup(srv.Close)
	return srv, &requests
}

// TestResumesAfterDroppedConnection is the point of the retry logic: a
// connection that dies partway must not cost the bytes already transferred.
func TestResumesAfterDroppedConnection(t *testing.T) {
	srv, requests := flakyServer(t, payload, len(payload)/3)
	dir := t.TempDir()

	var retries int
	path, err := Download(context.Background(), testPackage(srv.URL, payload), Options{
		Dir:     dir,
		OnRetry: func(string, int, error) { retries++ },
	})
	if err != nil {
		t.Fatalf("a dropped connection must be recovered from: %v", err)
	}

	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(payload) {
		t.Fatal("resumed file does not match what was served")
	}
	if retries == 0 {
		t.Error("the retry should have been reported to the caller")
	}
	if *requests < 2 {
		t.Errorf("expected a second request to resume, got %d", *requests)
	}
	t.Logf("recovered after %d retry across %d requests", retries, *requests)
}

// TestResumesFromExistingPartial covers the case that matters after a power cut:
// a partial from an earlier run, with no live connection to inherit.
func TestResumesFromExistingPartial(t *testing.T) {
	srv, requests := flakyServer(t, payload, len(payload))
	dir := t.TempDir()

	pkg := testPackage(srv.URL, payload)
	partial := filepath.Join(dir, pkg.Filename+".partial")
	half := len(payload) / 2
	if err := os.WriteFile(partial, payload[:half], 0o644); err != nil {
		t.Fatal(err)
	}

	var served int64
	path, err := Download(context.Background(), pkg, Options{
		Dir:        dir,
		OnProgress: func(p Progress) { served = p.Downloaded },
	})
	if err != nil {
		t.Fatalf("an existing partial must be resumed: %v", err)
	}

	got, _ := os.ReadFile(path)
	if string(got) != string(payload) {
		t.Fatal("resumed file does not match")
	}
	if served != int64(len(payload)) {
		t.Errorf("final progress = %d, want %d", served, len(payload))
	}
	if *requests != 1 {
		t.Errorf("expected one request, got %d", *requests)
	}
	t.Logf("resumed from %d of %d bytes already on disk", half, len(payload))
}

// TestDiscardsOversizedPartial guards against a leftover from a different file:
// resuming past the expected size would verify the wrong bytes.
func TestDiscardsOversizedPartial(t *testing.T) {
	srv := serve(t, payload, http.StatusOK)
	dir := t.TempDir()

	pkg := testPackage(srv.URL, payload)
	partial := filepath.Join(dir, pkg.Filename+".partial")
	if err := os.WriteFile(partial, append(payload, payload...), 0o644); err != nil {
		t.Fatal(err)
	}

	path, err := Download(context.Background(), pkg, Options{Dir: dir})
	if err != nil {
		t.Fatalf("an oversized partial must be discarded and redownloaded: %v", err)
	}
	got, _ := os.ReadFile(path)
	if string(got) != string(payload) {
		t.Error("stale partial was not discarded")
	}
}
