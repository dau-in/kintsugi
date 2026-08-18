// Command fetchimage downloads and verifies one base installation image.
//
// It exists to exercise the real pipeline stages end to end before the TUI
// does, on real data rather than fixtures.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/dau-in/kintsugi/pkg/catalog"
	"github.com/dau-in/kintsugi/pkg/downloader"
)

func main() {
	var (
		catalogPath = flag.String("catalog", filepath.Join("docs", "catalog.example.json"), "catalog to read")
		edition     = flag.String("edition", "win10-ltsc-2021", "edition id")
		sku         = flag.String("sku", "enterprise", "sku: enterprise or iot")
		arch        = flag.String("arch", "x64", "architecture")
		language    = flag.String("language", "en-us", "language")
		outDir      = flag.String("out", "", "directory to download into (required)")
	)
	flag.Parse()

	if *outDir == "" {
		fmt.Fprintln(os.Stderr, "-out is required: these images are several gigabytes, so the location is never guessed")
		os.Exit(2)
	}

	if err := run(*catalogPath, *edition, *sku, *arch, *language, *outDir); err != nil {
		fmt.Fprintf(os.Stderr, "\nfailed: %v\n", err)
		os.Exit(1)
	}
}

func run(catalogPath, editionID, sku, arch, language, outDir string) error {
	c, err := catalog.Load(catalogPath)
	if err != nil {
		return err
	}

	var edition catalog.Edition
	var found bool
	for _, e := range c.Editions {
		if e.ID == editionID {
			edition, found = e, true
			break
		}
	}
	if !found {
		return fmt.Errorf("no edition %q in the catalog", editionID)
	}

	img, ok := edition.SelectImage(sku, arch, language)
	if !ok {
		return fmt.Errorf("no image for %s/%s/%s in %s; available: %v",
			sku, arch, language, editionID, edition.Languages(sku, arch))
	}

	algo, _ := img.BestHash()
	fmt.Printf("%s\n", edition.DisplayName)
	fmt.Printf("  image     %s\n", img.Filename)
	fmt.Printf("  size      %.2f GB\n", float64(img.SizeBytes)/(1<<30))
	fmt.Printf("  verify    %s%s\n", algo, corroboration(img))
	fmt.Printf("  into      %s\n\n", outDir)

	// Ctrl+C must leave nothing half-written behind, which the downloader
	// already guarantees once the context is cancelled.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	start := time.Now()
	var lastLine time.Time

	path, err := downloader.DownloadImage(ctx, img, downloader.Options{
		Dir: outDir,
		OnProgress: func(p downloader.Progress) {
			if time.Since(lastLine) < time.Second && p.Percent() < 100 {
				return
			}
			lastLine = time.Now()
			elapsed := time.Since(start).Seconds()
			speed := float64(p.Downloaded) / (1 << 20) / elapsed
			fmt.Printf("\r  %5.1f%%  %6.2f / %6.2f GB  %5.1f MB/s      ",
				p.Percent(),
				float64(p.Downloaded)/(1<<30),
				float64(p.Total)/(1<<30),
				speed)
		},
	})
	fmt.Println()
	if err != nil {
		return err
	}

	fmt.Printf("\nverified in %s\n", time.Since(start).Round(time.Second))
	fmt.Printf("  %s\n", path)
	return nil
}

func corroboration(img catalog.Image) string {
	if img.HashCorroborated {
		return " (corroborated by an independent publisher)"
	}
	return " (single publisher; not independently corroborated)"
}
