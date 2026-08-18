//go:build integration

// These tests reach Microsoft's servers and move real update packages. They are
// excluded from the default build so `go test ./...` stays fast and offline;
// run them with:
//
//	go test -tags integration ./pkg/downloader/ -v -timeout 30m
//
// Their purpose is to prove the catalog describes reality: that every URL still
// resolves, that the recorded sizes and hashes match what Microsoft serves
// today, and that a downloaded package carries a valid Microsoft signature.
package downloader

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dau-in/kintsugi/pkg/catalog"
)

func loadCatalog(t *testing.T) *catalog.Catalog {
	t.Helper()
	c, err := catalog.Load(filepath.Join("..", "..", "docs", "catalog.example.json"))
	if err != nil {
		t.Fatalf("load catalog: %v", err)
	}
	return c
}

// TestCatalogURLsResolve checks every populated package in the catalog with a
// HEAD request. This is the cheap sweep that catches a stale or mistyped URL
// across all editions without moving gigabytes.
func TestCatalogURLsResolve(t *testing.T) {
	c := loadCatalog(t)
	client := &http.Client{Timeout: 60 * time.Second}

	var checked int
	for _, e := range c.Editions {
		for _, p := range e.Packages {
			if !p.Populated {
				continue
			}
			checked++

			t.Run(fmt.Sprintf("%s/%s", e.ID, p.Kind), func(t *testing.T) {
				req, err := http.NewRequest(http.MethodHead, p.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Fatalf("unreachable: %v", err)
				}
				defer resp.Body.Close()

				if resp.StatusCode != http.StatusOK {
					t.Fatalf("server returned %s", resp.Status)
				}
				if resp.ContentLength != p.SizeBytes {
					t.Errorf("server reports %d bytes, catalog says %d",
						resp.ContentLength, p.SizeBytes)
				}
				t.Logf("%s  %.1f MB  OK", p.KB, float64(resp.ContentLength)/(1<<20))
			})
		}
	}

	if checked == 0 {
		t.Fatal("no populated packages found in the catalog")
	}
	t.Logf("checked %d packages", checked)
}

// TestDownloadAndVerifySmallPackage runs the full pipeline stage against a real
// Microsoft package small enough to be quick: download, hash verification, and
// Authenticode. This is the end-to-end proof that catalog and downloader agree.
func TestDownloadAndVerifySmallPackage(t *testing.T) {
	pkg := findPackage(t, "win11-ltsc-2024", catalog.KindSetupDU)
	downloadAndVerify(t, pkg)
}

// TestDownloadAndVerifyCumulativeUpdate does the same against a full cumulative
// update, at realistic scale. Slower, and the one that matters.
func TestDownloadAndVerifyCumulativeUpdate(t *testing.T) {
	if os.Getenv("KINTSUGI_LARGE_DOWNLOAD") == "" {
		t.Skip("set KINTSUGI_LARGE_DOWNLOAD=1 to download a full cumulative update")
	}
	pkg := findPackage(t, "win10-ltsc-2021", catalog.KindLCU)
	downloadAndVerify(t, pkg)
}

func findPackage(t *testing.T, editionID string, kind catalog.PackageKind) catalog.Package {
	t.Helper()
	c := loadCatalog(t)
	for _, e := range c.Editions {
		if e.ID != editionID {
			continue
		}
		for _, p := range e.Packages {
			if p.Kind == kind {
				return p
			}
		}
	}
	t.Fatalf("no %s package found for %s", kind, editionID)
	return catalog.Package{}
}

func downloadAndVerify(t *testing.T, pkg catalog.Package) {
	t.Helper()

	dir := t.TempDir()
	start := time.Now()
	var lastLog time.Time

	path, err := Download(context.Background(), pkg, Options{
		Dir: dir,
		OnProgress: func(p Progress) {
			// Log sparsely: this is a test, not a progress bar.
			if time.Since(lastLog) < 3*time.Second && p.Percent() < 100 {
				return
			}
			lastLog = time.Now()
			t.Logf("  %5.1f%%  %6.1f / %6.1f MB",
				p.Percent(),
				float64(p.Downloaded)/(1<<20),
				float64(p.Total)/(1<<20))
		},
	})
	if err != nil {
		t.Fatalf("download failed: %v", err)
	}

	elapsed := time.Since(start)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}

	mb := float64(info.Size()) / (1 << 20)
	t.Logf("%s: %.1f MB in %s (%.1f MB/s)", pkg.KB, mb, elapsed.Round(time.Second),
		mb/elapsed.Seconds())
	t.Logf("hashes verified against the catalog")

	// Download already verified size and hashes; the signature is the
	// independent check that Microsoft actually produced this file.
	if err := VerifySignature(path); err != nil {
		t.Fatalf("Authenticode verification failed: %v", err)
	}
	t.Logf("Authenticode signature valid")
}

// TestCatalogISOsResolve checks every base image the catalog points at. These
// come from a mirror rather than Microsoft, so confirming that each URL is live
// and serves exactly the recorded number of bytes is the cheapest way to notice
// an item being taken down or replaced.
func TestCatalogISOsResolve(t *testing.T) {
	c := loadCatalog(t)
	client := &http.Client{Timeout: 90 * time.Second}

	for _, e := range c.Editions {
		t.Run(e.ID, func(t *testing.T) {
			var reachable int

			for _, s := range e.ISO.Sources {
				req, err := http.NewRequest(http.MethodHead, s.URL, nil)
				if err != nil {
					t.Fatal(err)
				}
				resp, err := client.Do(req)
				if err != nil {
					t.Logf("  %s unreachable: %v", s.Host, err)
					continue
				}
				resp.Body.Close()

				if resp.StatusCode != http.StatusOK {
					t.Logf("  %s returned %s", s.Host, resp.Status)
					continue
				}
				if resp.ContentLength != e.ISO.SizeBytes {
					t.Errorf("  %s serves %d bytes, catalog says %d",
						s.Host, resp.ContentLength, e.ISO.SizeBytes)
					continue
				}
				reachable++
				t.Logf("  %s  %.2f GB  OK", s.Host, float64(resp.ContentLength)/(1<<30))
			}

			// One dead mirror is survivable; none is not.
			if reachable == 0 {
				t.Errorf("no working source for %s: the edition cannot be built", e.ISO.Filename)
			}
			if !e.ISO.HashCorroborated {
				t.Logf("  note: hash not corroborated by an independent publisher")
			}
		})
	}
}
