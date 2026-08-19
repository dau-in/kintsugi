//go:build windows

// Command service runs the offline servicing sequence against an extracted
// medium, following Microsoft's documented order.
//
// The first run of this against a real image is the moment the project's central
// claim gets tested, so it is built to fail informatively: every DISM invocation
// is logged verbatim, mounts are tracked so an abort can undo them in the right
// order, and nothing is committed unless asked.
//
// Requires an elevated terminal; DISM refuses to mount otherwise.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"time"

	"github.com/dau-in/kintsugi/pkg/dism"
	"github.com/dau-in/kintsugi/pkg/iso"
)

func main() {
	var (
		media   = flag.String("media", "", "extracted media directory (required)")
		lcu     = flag.String("lcu", "", "cumulative update .msu (required)")
		work    = flag.String("work", "", "scratch directory (required)")
		index   = flag.Int("index", 1, "install.wim index to service")
		commit  = flag.Bool("commit", false, "save changes; without this the mount is discarded")
		doWinRE = flag.Bool("winre", true, "also service the nested winre.wim")
	)
	flag.Parse()

	if *media == "" || *lcu == "" || *work == "" {
		fmt.Fprintln(os.Stderr, "-media, -lcu and -work are all required")
		os.Exit(2)
	}

	if err := run(*media, *lcu, *work, *index, *commit, *doWinRE); err != nil {
		fmt.Fprintf(os.Stderr, "\nFAILED: %v\n", err)
		os.Exit(1)
	}
}

func run(media, lcu, work string, index int, commit, doWinRE bool) error {
	tc, err := iso.Detect()
	if err != nil {
		return err
	}
	if tc.DISMPath == "" {
		return fmt.Errorf("no dism.exe found")
	}

	installWim := filepath.Join(media, "sources", "install.wim")
	mainMount := filepath.Join(work, "mount-main")
	winreMount := filepath.Join(work, "mount-winre")
	winreWork := filepath.Join(work, "winre.wim")

	fmt.Printf("dism    %s\n", tc.DISMVersion)
	fmt.Printf("image   %s (index %d)\n", installWim, index)
	fmt.Printf("update  %s\n", filepath.Base(lcu))
	fmt.Printf("commit  %v\n\n", commit)

	// A mount table left dirty by an earlier run would make everything below
	// behave strangely, so refuse rather than pile on.
	if orphans, err := dism.ListOrphans(context.Background(), tc.DISMPath); err != nil {
		return fmt.Errorf("checking for existing mounts: %w", err)
	} else if len(orphans) > 0 {
		for _, o := range orphans {
			fmt.Printf("  existing mount: %s (%s)\n", o.MountDir, o.Status)
		}
		return fmt.Errorf("%d image(s) already mounted; run dism /Cleanup-Wim first", len(orphans))
	}

	for _, d := range []string{mainMount, winreMount} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}

	mounts := dism.NewMounts(tc.DISMPath)

	// The Signal Guard. Ctrl+C must not leave images mounted, so the cleanup
	// runs on a context that is deliberately *not* the one being cancelled.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	defer func() {
		if held := mounts.Active(); len(held) > 0 {
			fmt.Printf("\nreleasing %d mount(s)...\n", len(held))
			for _, err := range mounts.DiscardAll(context.Background(), dism.Options{}) {
				fmt.Printf("  %v\n", err)
			}
		}
		verifyClean(tc.DISMPath)
	}()

	logOpts := func(stage string) dism.Options {
		start := time.Now()
		return dism.Options{
			RawLog: os.Stdout,
			OnProgress: func(p dism.Progress) {
				fmt.Printf("\r  [%s] %5.1f%%  %s        ", stage, p.Percent,
					time.Since(start).Round(time.Second))
			},
			Tolerate: []uint32{dism.CodeCombinedCUOnWinPE, dism.CodePendingOperations},
		}
	}

	step := 0
	do := func(name string, fn func() error) error {
		step++
		fmt.Printf("\n=== %d. %s ===\n", step, name)
		start := time.Now()
		if err := fn(); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		fmt.Printf("\n  done in %s\n", time.Since(start).Round(time.Second))
		return nil
	}

	if err := do("mount install.wim", func() error {
		return mounts.Mount(ctx, installWim, index, mainMount, logOpts("mount"))
	}); err != nil {
		return err
	}

	if doWinRE {
		// winre.wim lives inside the image just mounted. It is copied out,
		// serviced separately, and copied back, because DISM cannot mount an
		// image that sits inside another mount.
		srcWinRE := filepath.Join(mainMount, "Windows", "System32", "Recovery", "winre.wim")

		if err := do("copy winre.wim out of the mounted image", func() error {
			return copyFile(srcWinRE, winreWork)
		}); err != nil {
			return err
		}

		if err := do("mount winre.wim", func() error {
			return mounts.Mount(ctx, winreWork, 1, winreMount, logOpts("winre"))
		}); err != nil {
			return err
		}

		if err := do("add cumulative update to winre.wim", func() error {
			return addPackage(ctx, tc.DISMPath, winreMount, lcu, logOpts("winre+cu"))
		}); err != nil {
			return err
		}

		if err := do("clean up winre.wim", func() error {
			return cleanup(ctx, tc.DISMPath, winreMount, true, logOpts("winre clean"))
		}); err != nil {
			return err
		}

		if err := do("unmount winre.wim", func() error {
			return mounts.Unmount(ctx, winreMount, commit, logOpts("winre unmount"))
		}); err != nil {
			return err
		}

		if commit {
			if err := do("copy serviced winre.wim back", func() error {
				return copyFile(winreWork, srcWinRE)
			}); err != nil {
				return err
			}
		}
	}

	// Microsoft applies the cumulative update to the main OS twice: once early,
	// where its servicing-stack half takes effect, and once last so it lands
	// after any component changes. With no language or feature additions in
	// between, the second pass is expected to be quick.
	if err := do("add cumulative update to install.wim (servicing stack pass)", func() error {
		return addPackage(ctx, tc.DISMPath, mainMount, lcu, logOpts("main+ssu"))
	}); err != nil {
		return err
	}

	if err := do("add cumulative update to install.wim (final pass)", func() error {
		return addPackage(ctx, tc.DISMPath, mainMount, lcu, logOpts("main+cu"))
	}); err != nil {
		return err
	}

	// ResetBase is deliberately absent here: Microsoft applies it to WinRE and
	// WinPE only. Size reduction on the main OS comes from the export instead.
	if err := do("clean up install.wim", func() error {
		return cleanup(ctx, tc.DISMPath, mainMount, false, logOpts("main clean"))
	}); err != nil {
		return err
	}

	if err := do("unmount install.wim", func() error {
		return mounts.Unmount(ctx, mainMount, commit, logOpts("main unmount"))
	}); err != nil {
		return err
	}

	fmt.Println("\nservicing completed")
	return nil
}

// addPackage applies a package, retrying once if the image asks for the newer
// servicing stack that this very package just installed.
//
// A combined SSU+LCU is two packages in one file. When the image's stack is
// older than the update expects, the first attempt installs the stack half and
// then stops, reporting 0x800F0823 and advising a retry. The second attempt
// finds the stack it needed and completes. One retry is the right number:
// a third would mean something else is wrong and looping would only hide it.
func addPackage(ctx context.Context, dismPath, imageDir, pkg string, opts dism.Options) error {
	opts.Path = dismPath
	opts.Args = []string{"/Image:" + imageDir, "/Add-Package", "/PackagePath:" + pkg}

	res, err := Run(ctx, opts)
	if err != nil && res.HasCode(dism.CodeNewServicingStackRequired) {
		fmt.Printf("\n  servicing stack updated by this package; retrying\n")
		res, err = Run(ctx, opts)
	}
	if err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		fmt.Printf("\n  note: dism reported %s but exited cleanly\n", res.Errors[0].Raw)
	}
	return nil
}

func cleanup(ctx context.Context, dismPath, imageDir string, resetBase bool, opts dism.Options) error {
	args := []string{"/Image:" + imageDir, "/Cleanup-Image", "/StartComponentCleanup"}
	if resetBase {
		args = append(args, "/ResetBase", "/Defer")
	}
	opts.Path = dismPath
	opts.Args = args
	_, err := Run(ctx, opts)
	return err
}

// Run wraps dism.Run so a tolerated failure is reported rather than fatal.
func Run(ctx context.Context, opts dism.Options) (dism.Result, error) {
	res, err := dism.Run(ctx, opts)
	if err != nil && isTolerated(err) {
		fmt.Printf("\n  tolerated: %v\n", err)
		return res, nil
	}
	return res, err
}

func isTolerated(err error) bool {
	return err != nil && errorsIs(err, dism.ErrToleratedFailure)
}

func errorsIs(err, target error) bool {
	for err != nil {
		if err == target {
			return true
		}
		u, ok := err.(interface{ Unwrap() error })
		if !ok {
			return false
		}
		err = u.Unwrap()
	}
	return false
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	defer out.Close()

	n, err := out.ReadFrom(in)
	if err != nil {
		return err
	}
	fmt.Printf("  %.1f MB\n", float64(n)/(1<<20))
	return out.Sync()
}

// verifyClean confirms the abort actually worked rather than assuming it did.
func verifyClean(dismPath string) {
	orphans, err := dism.ListOrphans(context.Background(), dismPath)
	if err != nil {
		fmt.Printf("could not verify the mount table: %v\n", err)
		return
	}
	if len(orphans) == 0 {
		fmt.Println("mount table clean")
		return
	}
	fmt.Printf("WARNING: %d mount(s) still held:\n", len(orphans))
	for _, o := range orphans {
		fmt.Printf("  %s (%s)\n", o.MountDir, o.Status)
	}
}
