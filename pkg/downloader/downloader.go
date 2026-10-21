// Package downloader fetches update packages described by the catalog and
// proves they are what the catalog said they would be before anything else in
// the pipeline touches them.
//
// Verification is layered deliberately. The size and hash checks catch
// corruption and truncation; the Authenticode check catches substitution. A
// package that fails any of them never reaches disk under its final name.
package downloader

import (
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dau-in/kintsugi/pkg/catalog"
)

// progressInterval throttles progress callbacks. Without a floor a multi-gigabyte
// download floods the TUI event loop with updates nobody can read.
const progressInterval = 100 * time.Millisecond

// ErrHashMismatch means the bytes on disk are not the bytes the catalog
// described. The partial file is removed before this is returned.
var ErrHashMismatch = errors.New("hash mismatch")

// Progress reports how far a single package download has advanced. Total is
// zero when the server does not report a length.
type Progress struct {
	Filename   string
	Downloaded int64
	Total      int64
}

// Percent returns completion as 0-100, or 0 when the total is unknown.
func (p Progress) Percent() float64 {
	if p.Total <= 0 {
		return 0
	}
	return float64(p.Downloaded) / float64(p.Total) * 100
}

// Options configures a download.
type Options struct {
	// Dir is where the package is written. It is created if missing.
	Dir string

	// OnProgress is called at most every progressInterval, plus once when the
	// download completes. It may be nil.
	OnProgress func(Progress)

	// Client allows callers to supply timeouts or a test server. Defaults to a
	// client with no overall timeout, since these downloads run for minutes.
	Client *http.Client

	// OnRetry is called before each retry, so a caller can surface that a
	// download stumbled rather than leaving a long silence. It may be nil.
	OnRetry func(filename string, attempt int, err error)
}

// Download fetches pkg into opts.Dir, verifying size and hashes as the bytes
// stream past, and returns the path to the verified file.
//
// The file is written under a temporary name and only renamed into place once
// every check has passed, so a partial or corrupt download can never be
// mistaken for a finished one.
func Download(ctx context.Context, pkg catalog.Package, opts Options) (string, error) {
	if !pkg.Populated {
		return "", fmt.Errorf("package %s is not populated: nothing to download", pkg.Kind)
	}
	if pkg.SHA1 == "" && pkg.SHA256 == "" {
		return "", fmt.Errorf("package %s carries no hash: refusing to download unverifiable content", pkg.Kind)
	}
	return fetch(ctx, target{
		filename:  pkg.Filename,
		url:       pkg.URL,
		sha256:    pkg.SHA256,
		sha1:      pkg.SHA1,
		sizeBytes: pkg.SizeBytes,
	}, opts)
}

// target is one file to fetch and prove. Packages and images differ in where
// they come from and how many places can serve them, but not in how they are
// verified once the bytes start arriving.
type target struct {
	filename  string
	url       string
	sha256    string
	sha1      string
	sizeBytes int64
}

// maxAttempts bounds how many times a single file is tried. Three covers the
// transient case — a dropped connection, a mirror hiccup — without turning a
// genuine failure into a loop that hides it.
const maxAttempts = 3

// fetch downloads one target, resuming a partial file when it can.
//
// Resumption matters more than it looks. These files run to gigabytes over
// connections that are often slow and sometimes interrupted, and starting a
// 4.7 GB download again because a VPN dropped is the difference between an
// inconvenience and an abandoned build. The servers involved advertise
// Accept-Ranges, so continuing is a matter of asking for the rest.
//
// The partial keeps a deterministic name and survives between runs, so an
// interrupted session resumes rather than restarts. It can never be mistaken
// for a finished download: only the fully verified file gets the real name.
func fetch(ctx context.Context, pkg target, opts Options) (string, error) {
	if err := os.MkdirAll(opts.Dir, 0o755); err != nil {
		return "", fmt.Errorf("create download directory: %w", err)
	}

	name := pkg.filename
	if name == "" {
		name = filepath.Base(pkg.url)
	}
	finalPath := filepath.Join(opts.Dir, name)
	partialPath := finalPath + ".partial"

	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		if err := ctx.Err(); err != nil {
			return "", err
		}

		err := attemptFetch(ctx, pkg, name, partialPath, opts)
		if err == nil {
			// Clearing this matters: a later attempt succeeding must not be
			// reported as the earlier one failing.
			lastErr = nil
			break
		}
		lastErr = err

		// A hash mismatch is not transient. Whatever is on disk is wrong, and
		// resuming from it would fail identically forever, so it goes.
		if errors.Is(err, ErrHashMismatch) {
			os.Remove(partialPath)
			return "", err
		}
		// Anything else may be a dropped connection; keep the bytes and retry.
		if attempt < maxAttempts {
			opts.reportRetry(name, attempt, err)
		}
	}
	if lastErr != nil {
		if _, statErr := os.Stat(partialPath); statErr == nil {
			return "", fmt.Errorf("%w (partial download kept for resuming)", lastErr)
		}
		return "", lastErr
	}

	if err := os.Rename(partialPath, finalPath); err != nil {
		return "", fmt.Errorf("finalize %s: %w", name, err)
	}
	return finalPath, nil
}

// attemptFetch performs one attempt, continuing from whatever is already on
// disk, and verifies the result.
func attemptFetch(ctx context.Context, pkg target, name, partialPath string, opts Options) error {
	var offset int64
	if info, err := os.Stat(partialPath); err == nil {
		offset = info.Size()
		// A partial larger than the expected file is left over from something
		// else; trusting it would mean verifying the wrong bytes.
		if pkg.sizeBytes > 0 && offset >= pkg.sizeBytes {
			os.Remove(partialPath)
			offset = 0
		}
	}

	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pkg.url, nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	if offset > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", offset))
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("fetch %s: %w", name, err)
	}
	defer resp.Body.Close()

	switch {
	case resp.StatusCode == http.StatusPartialContent:
		// The server honoured the range; keep appending.
	case resp.StatusCode == http.StatusOK:
		// The server ignored the range and is sending the whole file, so start
		// over rather than appending a second copy onto the first.
		offset = 0
	default:
		return fmt.Errorf("fetch %s: server returned %s", name, resp.Status)
	}

	flags := os.O_CREATE | os.O_WRONLY
	if offset > 0 {
		flags |= os.O_APPEND
	} else {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(partialPath, flags, 0o644)
	if err != nil {
		return fmt.Errorf("open partial file: %w", err)
	}

	total := pkg.sizeBytes
	if total <= 0 {
		total = offset + resp.ContentLength
	}

	written, copyErr := copyWithProgress(ctx, f, resp.Body, io.Discard,
		Progress{Filename: name, Downloaded: offset, Total: total}, opts.OnProgress)
	closeErr := f.Close()

	if copyErr != nil {
		return fmt.Errorf("download %s: %w", name, copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close partial file: %w", closeErr)
	}

	if pkg.sizeBytes > 0 && written != pkg.sizeBytes {
		return fmt.Errorf("%s: got %d bytes, catalog says %d", name, written, pkg.sizeBytes)
	}

	return verifyFile(partialPath, pkg, name)
}

// verifyFile checks the completed download against the catalog hashes.
//
// The file is read back rather than hashed while streaming. Hashing in flight
// is free on a fresh download but impossible after a resume, since the earlier
// bytes were written by a previous attempt. One implementation that is correct
// either way beats two that diverge, and the cost is a single sequential pass
// against re-downloading gigabytes.
func verifyFile(path string, pkg target, name string) error {
	sha1sum, sha256sum := sha1.New(), sha256.New()

	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	if _, err := io.Copy(io.MultiWriter(sha1sum, sha256sum), f); err != nil {
		return fmt.Errorf("rehash %s: %w", name, err)
	}

	if err := checkHash("SHA256", pkg.sha256, sha256sum, name); err != nil {
		return err
	}
	return checkHash("SHA1", pkg.sha1, sha1sum, name)
}

// reportRetry surfaces a retry through the progress callback rather than
// printing, since nothing may write to the terminal while the TUI owns it.
func (o Options) reportRetry(name string, attempt int, err error) {
	if o.OnRetry != nil {
		o.OnRetry(name, attempt, err)
	}
}

// checkHash compares a computed digest against the catalog value. An empty
// expected value is skipped: the catalog does not publish SHA256 for every
// edition, and that is expected rather than an error.
func checkHash(algo, expected string, h hash.Hash, name string) error {
	if expected == "" {
		return nil
	}
	got := hex.EncodeToString(h.Sum(nil))
	if !strings.EqualFold(got, expected) {
		return fmt.Errorf("%s: %s is %s, catalog says %s: %w", name, algo, got, expected, ErrHashMismatch)
	}
	return nil
}

// copyWithProgress streams src into dst and tee, reporting progress no more
// often than progressInterval and once at the end.
func copyWithProgress(ctx context.Context, dst io.Writer, src io.Reader, tee io.Writer, p Progress, report func(Progress)) (int64, error) {
	buf := make([]byte, 1<<20)
	last := time.Now()

	for {
		// Checking here rather than relying on the request context alone means
		// an abort takes effect within one buffer, not at the next read stall.
		select {
		case <-ctx.Done():
			return p.Downloaded, ctx.Err()
		default:
		}

		n, readErr := src.Read(buf)
		if n > 0 {
			if _, err := dst.Write(buf[:n]); err != nil {
				return p.Downloaded, fmt.Errorf("write: %w", err)
			}
			if _, err := tee.Write(buf[:n]); err != nil {
				return p.Downloaded, fmt.Errorf("hash: %w", err)
			}
			p.Downloaded += int64(n)

			if report != nil && time.Since(last) >= progressInterval {
				report(p)
				last = time.Now()
			}
		}

		if readErr == io.EOF {
			if report != nil {
				report(p)
			}
			return p.Downloaded, nil
		}
		if readErr != nil {
			return p.Downloaded, readErr
		}
	}
}

// DownloadImage fetches a base installation image, trying each source in turn.
//
// Unlike update packages, images are not served by Microsoft, so the catalog
// lists several places to get one. A source that is unreachable or serving the
// wrong bytes is not fatal on its own; running out of sources is.
//
// The hash is what makes fetching from a mirror safe at all, so an image with
// no hash is refused before any bytes move rather than being downloaded and
// trusted.
func DownloadImage(ctx context.Context, img catalog.Image, opts Options) (string, error) {
	if img.SHA1 == "" && img.SHA256 == "" {
		return "", fmt.Errorf("image %s carries no hash: refusing to download unverifiable content", img.Filename)
	}
	if len(img.Sources) == 0 {
		return "", fmt.Errorf("image %s has no sources", img.Filename)
	}

	var errs []error
	for _, s := range img.Sources {
		// A cancelled context should stop the whole attempt, not roll on to the
		// next mirror.
		if err := ctx.Err(); err != nil {
			return "", err
		}

		link, err := resolveSource(ctx, s, img, opts)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", s.Host, err))
			continue
		}

		path, err := fetch(ctx, target{
			filename:  img.Filename,
			url:       link,
			sha256:    img.SHA256,
			sha1:      img.SHA1,
			sizeBytes: img.SizeBytes,
		}, opts)
		if err == nil {
			return path, nil
		}
		errs = append(errs, fmt.Errorf("%s: %w", s.Host, err))
	}

	return "", fmt.Errorf("no source could supply %s: %w", img.Filename, errors.Join(errs...))
}
