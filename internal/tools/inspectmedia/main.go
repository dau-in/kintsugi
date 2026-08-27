//go:build windows

// Command inspectmedia reports what an extracted installation medium actually
// contains, so it can be compared against what the catalog claims.
//
// This is the first point where the two halves of the project meet: the catalog
// says an edition is build X at revision Y, and the image either agrees or it
// does not. Everything downstream assumes they agree, so it is worth checking
// once, out loud, rather than discovering a mismatch after a forty-minute run.
//
// DISM requires elevation even to read image metadata, so this must run from an
// elevated terminal.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/dau-in/kintsugi/internal/winver"
	"github.com/dau-in/kintsugi/pkg/dism"
	"github.com/dau-in/kintsugi/pkg/iso"
)

func main() {
	media := flag.String("media", "", "extracted media directory (required)")
	flag.Parse()

	if *media == "" {
		fmt.Fprintln(os.Stderr, "-media is required")
		os.Exit(2)
	}
	if err := run(*media); err != nil {
		fmt.Fprintf(os.Stderr, "\nfailed: %v\n", err)
		os.Exit(1)
	}
}

func run(media string) error {
	tc, err := iso.Detect()
	if err != nil {
		return err
	}
	if tc.DISMPath == "" {
		return fmt.Errorf("no dism.exe found")
	}
	fmt.Printf("dism %s\n", tc.DISMVersion)
	fmt.Printf("media %s\n\n", media)

	// Binaries that must stay in step with the serviced boot.wim. Recording
	// their versions before servicing makes it obvious afterwards whether the
	// copy step actually happened.
	//
	// Note which file is not here: bootmgfw.efi. It lives on an installed
	// system's EFI system partition, never on installation media, so listing it
	// produced a permanent "absent" that taught the reader to skim past this
	// section. The boot manager the media actually carries is bootmgr.efi at
	// the root, and it is one of the files servicing replaces.
	//
	// setup.exe on 24H2 media is a stub whose version stays at 26100.1 however
	// current the disc is; setuphost.exe is where the real revision shows.
	// Reading only setup.exe would suggest the copy never happened.
	fmt.Println("== media binaries ==")
	for _, rel := range []string{
		"setup.exe",
		filepath.Join("sources", "setup.exe"),
		filepath.Join("sources", "setuphost.exe"),
		"bootmgr",
		"bootmgr.efi",
		filepath.Join("efi", "boot", "bootx64.efi"),
	} {
		p := filepath.Join(media, rel)
		v, err := winver.FileVersion(p)
		switch {
		case os.IsNotExist(err):
			fmt.Printf("  %-34s absent\n", rel)
		case err != nil:
			fmt.Printf("  %-34s unreadable: %v\n", rel, err)
		default:
			fmt.Printf("  %-34s %s\n", rel, v)
		}
	}

	for _, wim := range []string{"install.wim", "boot.wim"} {
		path := filepath.Join(media, "sources", wim)
		if _, err := os.Stat(path); err != nil {
			fmt.Printf("\n== %s ==\n  absent\n", wim)
			continue
		}

		fmt.Printf("\n== %s ==\n", wim)
		res, err := dism.Run(context.Background(), dism.Options{
			Path:   tc.DISMPath,
			Args:   []string{"/Get-WimInfo", "/WimFile:" + path},
			RawLog: prefixWriter{os.Stdout},
		})
		if err != nil {
			return fmt.Errorf("%s: %w", wim, err)
		}
		if len(res.Errors) > 0 {
			return fmt.Errorf("%s: dism reported %s", wim, res.Errors[0].Raw)
		}
	}

	return nil
}

// prefixWriter indents DISM's raw output so it is distinguishable from this
// tool's own reporting.
type prefixWriter struct{ w *os.File }

func (p prefixWriter) Write(b []byte) (int, error) {
	fmt.Fprintf(p.w, "  %s", b)
	return len(b), nil
}
