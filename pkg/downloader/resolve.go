package downloader

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/dau-in/kintsugi/pkg/catalog"
)

// resolveSource returns the address to fetch an image from.
//
// Most sources are the file itself. A source that issues short-lived signed
// links is asked for one here, at the moment of fetching, because a link in the
// catalog would have expired long before anyone used it.
//
// What the endpoint says about the file is checked against the catalog before
// any bytes move. That is not what makes the download safe — the hash on the
// finished file does that, as for every mirror — but a mirror describing a
// different file is cheaper to refuse now than after 2.5 GB.
func resolveSource(ctx context.Context, s catalog.Source, img catalog.Image, opts Options) (string, error) {
	switch s.Resolve {
	case "":
		return s.URL, nil
	case catalog.ResolveNTriverDrive:
		return resolveNTriverDrive(ctx, s.URL, img, opts)
	default:
		return "", fmt.Errorf("unknown resolve %q", s.Resolve)
	}
}

// ntriverLink is NTriver Drive's answer to a link request.
type ntriverLink struct {
	Success  bool   `json:"success"`
	URL      string `json:"url"`
	Filename string `json:"filename"`
	SHA256   string `json:"sha256"`
	Bytes    int64  `json:"bytes"`
}

func resolveNTriverDrive(ctx context.Context, endpoint string, img catalog.Image, opts Options) (string, error) {
	client := opts.Client
	if client == nil {
		client = &http.Client{}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return "", fmt.Errorf("build link request: %w", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("request link: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("request link: server returned %s", resp.Status)
	}

	var link ntriverLink
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&link); err != nil {
		return "", fmt.Errorf("parse link: %w", err)
	}
	if !link.Success || link.URL == "" {
		return "", fmt.Errorf("no link issued for %s", img.Filename)
	}
	// The mirror may know the file by Microsoft's name while the catalog keeps
	// the name another mirror serves it under.
	if link.Filename != img.Filename && link.Filename != img.MicrosoftFilename {
		return "", fmt.Errorf("link is for %s, not %s", link.Filename, img.Filename)
	}
	if img.SizeBytes > 0 && link.Bytes != img.SizeBytes {
		return "", fmt.Errorf("mirror holds %d bytes, catalog says %d", link.Bytes, img.SizeBytes)
	}
	if img.SHA256 != "" && link.SHA256 != "" && !strings.EqualFold(img.SHA256, link.SHA256) {
		return "", fmt.Errorf("mirror publishes SHA256 %s, catalog says %s: %w", link.SHA256, img.SHA256, ErrHashMismatch)
	}

	u, err := url.Parse(link.URL)
	if err != nil || u.Scheme != "https" {
		return "", fmt.Errorf("issued link %q is not an https URL", link.URL)
	}
	return link.URL, nil
}
