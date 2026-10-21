package downloader

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/dau-in/kintsugi/pkg/catalog"
)

// ntriverMirror stands in for NTriver Drive: one endpoint issuing links, one
// serving the file. It counts file requests so a test can prove a refusal
// happened before any bytes moved.
func ntriverMirror(t *testing.T, describe func(link *ntriverLink)) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var fileHits atomic.Int32
	mux := http.NewServeMux()
	srv := httptest.NewTLSServer(mux)
	mux.HandleFunc("/api/drive/generate-link", func(w http.ResponseWriter, r *http.Request) {
		_, s2 := hashes(payload)
		link := ntriverLink{
			Success:  true,
			URL:      srv.URL + "/db/test.iso?sig=x",
			Filename: r.URL.Query().Get("filename"),
			SHA256:   s2,
			Bytes:    int64(len(payload)),
		}
		describe(&link)
		json.NewEncoder(w).Encode(link)
	})
	mux.HandleFunc("/db/test.iso", func(w http.ResponseWriter, r *http.Request) {
		fileHits.Add(1)
		w.Write(payload)
	})
	t.Cleanup(srv.Close)
	return srv, &fileHits
}

func ntriverImage(srv *httptest.Server) catalog.Image {
	s1, s2 := hashes(payload)
	return catalog.Image{
		Filename:  "test.iso",
		SizeBytes: int64(len(payload)),
		SHA1:      s1,
		SHA256:    s2,
		Sources: []catalog.Source{{
			Host:    "ntriver.org",
			URL:     srv.URL + "/api/drive/generate-link?filename=test.iso",
			Resolve: catalog.ResolveNTriverDrive,
		}},
	}
}

func TestNTriverLinkIsResolvedAndVerified(t *testing.T) {
	srv, hits := ntriverMirror(t, func(*ntriverLink) {})
	path, err := DownloadImage(context.Background(), ntriverImage(srv),
		Options{Dir: t.TempDir(), Client: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Errorf("file fetched %d times, want 1", hits.Load())
	}
	if path == "" {
		t.Error("no path returned")
	}
}

// A mirror that describes a different file is refused before it is fetched.
func TestNTriverRefusesMismatchBeforeFetching(t *testing.T) {
	cases := map[string]func(*ntriverLink){
		"size":     func(l *ntriverLink) { l.Bytes++ },
		"sha256":   func(l *ntriverLink) { l.SHA256 = "00" },
		"filename": func(l *ntriverLink) { l.Filename = "other.iso" },
		"failure":  func(l *ntriverLink) { l.Success = false },
	}
	for name, describe := range cases {
		t.Run(name, func(t *testing.T) {
			srv, hits := ntriverMirror(t, describe)
			_, err := DownloadImage(context.Background(), ntriverImage(srv),
				Options{Dir: t.TempDir(), Client: srv.Client()})
			if err == nil {
				t.Fatal("a mirror describing a different file must be refused")
			}
			if hits.Load() != 0 {
				t.Errorf("file fetched %d times before the refusal", hits.Load())
			}
			if name == "sha256" && !errors.Is(err, ErrHashMismatch) {
				t.Errorf("a published hash that disagrees is a hash mismatch, got %v", err)
			}
		})
	}
}
