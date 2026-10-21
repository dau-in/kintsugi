// Command fetchpkg downloads and verifies the update packages for one edition.
//
// It is the package-side counterpart to fetchimage, and it exists in the
// repository rather than as a binary somebody built once: the servicing run
// reads a directory of .msu and .cab files, and how those files got there is
// part of the pipeline, not a detail. Every file is hash-checked and, on
// Windows, has its Authenticode signature verified before it is considered
// downloaded.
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
		edition     = flag.String("edition", "", "edition id (required)")
		outDir      = flag.String("out", "", "directory to download into (required)")
		only        = flag.String("only", "", "download just this KB, e.g. KB5120710")
		arch        = flag.String("arch", "x64", "architecture of the packages")
	)
	flag.Parse()

	if *edition == "" || *outDir == "" {
		fmt.Fprintln(os.Stderr, "-edition and -out are required")
		os.Exit(2)
	}

	if err := run(*catalogPath, *edition, *arch, *outDir, *only); err != nil {
		fmt.Fprintf(os.Stderr, "\nfailed: %v\n", err)
		os.Exit(1)
	}
}

func run(catalogPath, editionID, arch, outDir, only string) error {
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

	all := edition.PackagesFor(arch)
	if len(all) == 0 {
		return fmt.Errorf("edition %q declares no %s packages", editionID, arch)
	}
	pkgs := all
	if only != "" {
		pkgs = nil
		for _, p := range all {
			if p.KB == only {
				pkgs = append(pkgs, p)
			}
		}
		if len(pkgs) == 0 {
			return fmt.Errorf("edition %q declares no %s package %s", editionID, arch, only)
		}
	}

	fmt.Printf("%s\n", edition.DisplayName)
	fmt.Printf("  packages  %d\n", len(pkgs))
	fmt.Printf("  into      %s\n\n", outDir)

	// Ctrl+C must leave nothing half-written behind. The downloader keeps its
	// partial file deliberately, so an interrupted download resumes rather than
	// starting the gigabytes again.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	overall := time.Now()
	for _, p := range pkgs {
		// Packages are applied in this order too, so downloading in it keeps
		// the output readable against the servicing log.
		fmt.Printf("  %s (%s), %.2f GB\n", p.KB, p.Kind, float64(p.SizeBytes)/(1<<30))

		start := time.Now()
		var lastLine time.Time
		path, err := downloader.Download(ctx, p, downloader.Options{
			Dir: outDir,
			OnProgress: func(pr downloader.Progress) {
				if time.Since(lastLine) < time.Second && pr.Percent() < 100 {
					return
				}
				lastLine = time.Now()
				elapsed := time.Since(start).Seconds()
				speed := float64(pr.Downloaded) / (1 << 20) / elapsed
				fmt.Printf("\r    %5.1f%%  %6.2f / %6.2f GB  %5.1f MB/s      ",
					pr.Percent(),
					float64(pr.Downloaded)/(1<<30),
					float64(pr.Total)/(1<<30),
					speed)
			},
		})
		fmt.Println()
		if err != nil {
			return fmt.Errorf("%s (%s): %w", p.KB, p.Kind, err)
		}
		fmt.Printf("    verified in %s\n    %s\n\n", time.Since(start).Round(time.Second), path)
	}

	fmt.Printf("all packages verified in %s\n", time.Since(overall).Round(time.Second))
	return nil
}
