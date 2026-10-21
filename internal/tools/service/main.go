//go:build windows

// Command service runs the offline servicing sequence against an extracted
// medium, following Microsoft's documented order.
//
// It is organised in phases so a long run can be resumed part-way rather than
// repeated from the start: servicing install.wim alone takes over an hour, and
// losing that to a mistake in a later step would be expensive.
//
// Requires an elevated terminal; DISM refuses to mount otherwise.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dau-in/kintsugi/pkg/catalog"
	"github.com/dau-in/kintsugi/pkg/dism"
	"github.com/dau-in/kintsugi/pkg/iso"
)

func main() {
	var (
		media       = flag.String("media", "", "extracted media directory (required)")
		catalogPath = flag.String("catalog", "", "catalog to read (required)")
		editionID   = flag.String("edition", "", "edition id (required)")
		pkgDir      = flag.String("packages", "", "directory holding the downloaded packages (required)")
		work        = flag.String("work", "", "scratch directory (required)")
		sku         = flag.String("sku", "", "sku to service: iot or non-iot (required)")
		arch        = flag.String("arch", "x64", "architecture of the medium")
		language    = flag.String("language", "en-us", "language of the medium")
		index       = flag.Int("index", 0, "override the install.wim index; normally the catalog decides")
		commit      = flag.Bool("commit", false, "save changes; without this every mount is discarded")
		phases      = flag.String("phases", "install,boot,media,iso", "comma-separated phases to run")
		outISO      = flag.String("out", "", "path of the ISO to build (iso phase)")
	)
	flag.Parse()

	if *media == "" || *catalogPath == "" || *editionID == "" || *pkgDir == "" || *work == "" || *sku == "" {
		fmt.Fprintln(os.Stderr, "-media, -catalog, -edition, -sku, -packages and -work are all required")
		os.Exit(2)
	}

	r := &run{
		media: *media, catalogPath: *catalogPath, editionID: *editionID, pkgDir: *pkgDir, work: *work,
		sku: *sku, arch: *arch, language: *language,
		index: *index, commit: *commit, outISO: *outISO,
		phases: split(*phases),
	}
	if err := r.execute(); err != nil {
		fmt.Fprintf(os.Stderr, "\nFAILED: %v\n", err)
		os.Exit(1)
	}
}

func split(s string) map[string]bool {
	out := map[string]bool{}
	for p := range strings.SplitSeq(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out[p] = true
		}
	}
	return out
}

type run struct {
	media, catalogPath, editionID, pkgDir, work, outISO string
	sku, arch, language                                 string
	index                                               int
	commit                                              bool
	phases                                              map[string]bool

	edition catalog.Edition
	image   catalog.Image

	cuDir string

	tc     iso.Toolchain
	mounts *dism.Mounts
	ctx    context.Context
	step   int
}

func (r *run) execute() error {
	tc, err := iso.Detect()
	if err != nil {
		return err
	}
	if tc.DISMPath == "" {
		return fmt.Errorf("no dism.exe found")
	}
	r.tc = tc

	c, err := catalog.Load(r.catalogPath)
	if err != nil {
		return err
	}
	var found bool
	for _, e := range c.Editions {
		if e.ID == r.editionID {
			r.edition, found = e, true
		}
	}
	if !found {
		return fmt.Errorf("no edition %q in the catalog", r.editionID)
	}

	// The index comes from the catalog, because it is a property of the disc
	// rather than of the request. On the LTSC 2024 IoT media index 1 is
	// Enterprise LTSC and index 2 is IoT Enterprise LTSC, so servicing a fixed
	// 1 would quietly build Non-IoT media for an IoT run.
	//
	// An explicit -index still wins, for inspecting a disc the catalog has not
	// described yet, and says so out loud rather than passing for normal.
	img, ok := r.edition.SelectImage(r.sku, r.arch, r.language)
	if !ok {
		return fmt.Errorf("no %s/%s/%s image for edition %q", r.sku, r.arch, r.language, r.editionID)
	}
	r.image = img
	if len(r.edition.PackagesFor(r.arch)) == 0 {
		return fmt.Errorf("edition %q has no %s packages: servicing would produce a stock disc", r.editionID, r.arch)
	}
	origin := "from the catalog"
	if r.index != 0 {
		origin = "overridden on the command line"
	} else {
		idx, err := img.IndexFor(r.sku)
		if err != nil {
			return err
		}
		r.index = idx
	}

	fmt.Printf("dism    %s\n", tc.DISMVersion)
	fmt.Printf("oscdimg %s\n", orNone(tc.OscdimgPath))
	fmt.Printf("media   %s\n", r.media)
	fmt.Printf("sku     %s\n", r.sku)
	fmt.Printf("arch    %s\n", r.arch)
	fmt.Printf("index   %d, %s (%s)\n", r.index, describeIndex(img, r.index), origin)
	fmt.Printf("commit  %v\n", r.commit)
	fmt.Printf("phases  %s\n\n", strings.Join(keys(r.phases), ", "))

	// A mount table left dirty by an earlier run would make everything below
	// behave strangely, so refuse rather than pile on.
	orphans, err := dism.ListOrphans(context.Background(), tc.DISMPath)
	if err != nil {
		return fmt.Errorf("checking for existing mounts: %w", err)
	}
	if len(orphans) > 0 {
		for _, o := range orphans {
			fmt.Printf("  existing mount: %s (%s)\n", o.MountDir, o.Status)
		}
		return fmt.Errorf("%d image(s) already mounted; run dism /Cleanup-Wim first", len(orphans))
	}

	r.mounts = dism.NewMounts(tc.DISMPath)

	// The Signal Guard. Ctrl+C must not leave images mounted, so cleanup runs on
	// a context that is deliberately not the one being cancelled.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	r.ctx = ctx
	defer func() {
		if held := r.mounts.Active(); len(held) > 0 {
			fmt.Printf("\nreleasing %d mount(s)...\n", len(held))
			for _, err := range r.mounts.DiscardAll(context.Background(), dism.Options{}) {
				fmt.Printf("  %v\n", err)
			}
		}
		r.verifyClean()
	}()

	if err := r.stageCUFolder(); err != nil {
		return fmt.Errorf("staging the update folder: %w", err)
	}

	start := time.Now()

	if r.phases["install"] {
		if err := r.serviceInstall(); err != nil {
			return err
		}
	}
	if r.phases["boot"] {
		if err := r.serviceBoot(); err != nil {
			return err
		}
	}
	if r.phases["media"] {
		if err := r.updateMedia(); err != nil {
			return err
		}
	}
	if r.phases["iso"] {
		if err := r.buildISO(); err != nil {
			return err
		}
	}

	fmt.Printf("\nall requested phases completed in %s\n", time.Since(start).Round(time.Second))
	return nil
}

// ---------- phases ----------

func (r *run) serviceInstall() error {
	installWim := filepath.Join(r.media, "sources", "install.wim")
	mainMount := filepath.Join(r.work, "mount-main")
	winreMount := filepath.Join(r.work, "mount-winre")
	winreWork := filepath.Join(r.work, "winre.wim")
	srcWinRE := filepath.Join(mainMount, "Windows", "System32", "Recovery", "winre.wim")

	if err := r.do("mount install.wim", func() error {
		return r.mounts.Mount(r.ctx, installWim, r.index, mainMount, r.opts("mount"))
	}); err != nil {
		return err
	}

	// winre.wim sits inside the image just mounted. DISM cannot mount an image
	// that lives inside another mount, so it is copied out, serviced, and put
	// back.
	if err := r.do("copy winre.wim out of the mounted image", func() error {
		return copyFile(srcWinRE, winreWork)
	}); err != nil {
		return err
	}

	if err := r.do("mount winre.wim", func() error {
		return r.mounts.Mount(r.ctx, winreWork, 1, winreMount, r.opts("winre"))
	}); err != nil {
		return err
	}

	// WinRE takes the servicing packages and then the Safe OS Dynamic Update,
	// which is the package written specifically for the recovery environment.
	if err := r.do("apply packages to winre.wim", func() error {
		return r.applyPackages("winre", winreMount, passFull, "winre")
	}); err != nil {
		return err
	}

	// ResetBase belongs here and not on the main OS: Microsoft applies it to
	// WinRE and WinPE only.
	if err := r.do("clean up winre.wim", func() error {
		return r.cleanup(winreMount, true, r.opts("winre clean"))
	}); err != nil {
		return err
	}

	if err := r.do("unmount winre.wim", func() error {
		return r.mounts.Unmount(r.ctx, winreMount, r.commit, r.opts("winre unmount"))
	}); err != nil {
		return err
	}

	if r.commit {
		winreExported := filepath.Join(r.work, "winre-exported.wim")
		if err := r.do("export winre.wim", func() error {
			return r.export(winreWork, 1, winreExported, r.opts("winre export"))
		}); err != nil {
			return err
		}
		if err := r.do("copy serviced winre.wim back into the image", func() error {
			return copyFile(winreExported, srcWinRE)
		}); err != nil {
			return err
		}
	}

	// A combined package is applied twice: once early, where its servicing-stack
	// half takes effect, and once last so it lands after any component changes.
	//
	// An edition on the separate strategy skips the early pass, because it has
	// nothing to do there. Its servicing stack arrives as its own package at
	// apply_order 1, ahead of the cumulative update, so the chicken-and-egg the
	// early pass exists to break never occurs. Running it anyway would re-apply
	// packages that are already in the image, and the two outcomes of that are
	// a silent no-op or CBS_E_NOT_APPLICABLE — which Microsoft raises when
	// "the files that are already installed are already of a higher version
	// than the ones that are pending", and which would abort the run.
	//
	// This is rule 2: the strategy decides. Ordering still comes from
	// apply_order, so a new chain shape needs no change here.
	if r.edition.Strategy == catalog.StrategyCombined {
		if err := r.do("apply packages to install.wim (servicing stack pass)", func() error {
			return r.applyPackages("install", mainMount, passServicing, "main+ssu")
		}); err != nil {
			return err
		}
	} else {
		fmt.Printf("\n  %s strategy: the servicing stack is its own package, so the early pass is skipped\n", r.edition.Strategy)
	}
	if err := r.do("apply packages to install.wim (final pass)", func() error {
		return r.applyPackages("install", mainMount, passFinal, "main+cu")
	}); err != nil {
		return err
	}

	if err := r.do("clean up install.wim", func() error {
		return r.cleanup(mainMount, false, r.opts("main clean"))
	}); err != nil {
		return err
	}

	if err := r.do("unmount install.wim", func() error {
		return r.mounts.Unmount(r.ctx, mainMount, r.commit, r.opts("main unmount"))
	}); err != nil {
		return err
	}

	if r.commit {
		// The export is what actually shrinks the image; cleanup only marks
		// components as removable. Exporting a single index also drops the
		// edition the user did not ask for.
		exported := filepath.Join(r.work, "install-exported.wim")
		if err := r.do("export install.wim", func() error {
			return r.export(installWim, r.index, exported, r.opts("main export"))
		}); err != nil {
			return err
		}
		if err := r.do("replace install.wim on the medium", func() error {
			return replaceFile(exported, installWim)
		}); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) serviceBoot() error {
	bootWim := filepath.Join(r.media, "sources", "boot.wim")
	bootMount := filepath.Join(r.work, "mount-boot")
	exported := filepath.Join(r.work, "boot-exported.wim")

	_ = os.Remove(exported)

	// boot.wim carries WinPE at index 1 and Windows Setup at index 2. Both are
	// serviced; index 2 is also where the binaries the medium must match come
	// from.
	for idx := 1; idx <= 2; idx++ {
		if err := r.do(fmt.Sprintf("mount boot.wim index %d", idx), func() error {
			return r.mounts.Mount(r.ctx, bootWim, idx, bootMount, r.opts("boot mount"))
		}); err != nil {
			return err
		}

		if err := r.do(fmt.Sprintf("apply packages to boot.wim index %d", idx), func() error {
			return r.applyPackages("boot", bootMount, passFinal, "boot+cu")
		}); err != nil {
			return err
		}

		if err := r.do(fmt.Sprintf("clean up boot.wim index %d", idx), func() error {
			return r.cleanup(bootMount, true, r.opts("boot clean"))
		}); err != nil {
			return err
		}

		if idx == 2 {
			// Saved before unmounting, because after this the mount is gone.
			// Windows Setup fails at install time if these do not match the
			// serviced boot.wim.
			if err := r.do("save setup binaries and boot manager from boot.wim", func() error {
				return r.saveBootBinaries(bootMount)
			}); err != nil {
				return err
			}
		}

		if err := r.do(fmt.Sprintf("unmount boot.wim index %d", idx), func() error {
			return r.mounts.Unmount(r.ctx, bootMount, r.commit, r.opts("boot unmount"))
		}); err != nil {
			return err
		}

		if r.commit {
			if err := r.do(fmt.Sprintf("export boot.wim index %d", idx), func() error {
				return r.export(bootWim, idx, exported, r.opts("boot export"))
			}); err != nil {
				return err
			}
		}
	}

	if r.commit {
		if err := r.do("replace boot.wim on the medium", func() error {
			return replaceFile(exported, bootWim)
		}); err != nil {
			return err
		}
	}
	return nil
}

// saveBootBinaries copies the files that must stay in step with the serviced
// boot.wim into the scratch directory.
func (r *run) saveBootBinaries(bootMount string) error {
	saved := filepath.Join(r.work, "boot-binaries")
	if err := os.MkdirAll(saved, 0o755); err != nil {
		return err
	}

	// setuphost.exe is absent from older boot images; its absence is not an
	// error, only its silent omission would be.
	wanted := []string{
		filepath.Join("sources", "setup.exe"),
		filepath.Join("sources", "setuphost.exe"),
		filepath.Join("Windows", "boot", "efi", "bootmgfw.efi"),
		filepath.Join("Windows", "boot", "efi", "bootmgr.efi"),
		filepath.Join("Windows", "boot", "efi", "boot.stl"),
	}
	for _, rel := range wanted {
		src := filepath.Join(bootMount, rel)
		if _, err := os.Stat(src); err != nil {
			fmt.Printf("  %-24s not present in this image\n", filepath.Base(rel))
			continue
		}
		if err := copyFile(src, filepath.Join(saved, filepath.Base(rel))); err != nil {
			return err
		}
		fmt.Printf("  saved %s\n", filepath.Base(rel))
	}
	return nil
}

// updateMedia puts the saved binaries onto the medium.
//
// Boot manager files are matched by name wherever they appear rather than at an
// assumed path: efi\microsoft\boot\bootmgfw.efi does not exist on all media,
// and hardcoding it fails silently.
func (r *run) updateMedia() error {
	saved := filepath.Join(r.work, "boot-binaries")

	// The Setup Dynamic Update is not a DISM package at all: it is expanded over
	// the medium's sources folder. Windows 10 no longer ships one, so this is
	// skipped for those editions rather than being an error.
	for _, p := range r.packagesFor("media_sources") {
		if p.Kind != catalog.KindSetupDU {
			continue
		}
		pkg := filepath.Join(r.pkgDir, p.Filename)
		if err := r.do(fmt.Sprintf("expand %s onto the medium", p.KB), func() error {
			cmd := exec.CommandContext(r.ctx,
				filepath.Join(os.Getenv("SystemRoot"), "System32", "expand.exe"),
				pkg, "-F:*", filepath.Join(r.media, "sources"))
			out, err := cmd.CombinedOutput()
			lines := strings.Split(strings.TrimSpace(string(out)), "\n")
			fmt.Printf("  %s\n", strings.TrimSpace(lines[len(lines)-1]))
			return err
		}); err != nil {
			return err
		}
	}

	if pkgs := r.packagesFor(catalog.TargetFirstBoot); len(pkgs) > 0 {
		if err := r.do("stage first-boot updates on the medium", func() error {
			return r.stageFirstBoot(pkgs)
		}); err != nil {
			return err
		}
	}

	return r.do("copy serviced binaries onto the medium", func() error {
		for _, name := range []string{"setup.exe", "setuphost.exe"} {
			src := filepath.Join(saved, name)
			if _, err := os.Stat(src); err != nil {
				continue
			}
			dst := filepath.Join(r.media, "sources", name)
			if err := replaceFile(src, dst); err != nil {
				return err
			}
			fmt.Printf("  sources\\%s\n", name)
		}

		bootmgfw := filepath.Join(saved, "bootmgfw.efi")
		bootmgr := filepath.Join(saved, "bootmgr.efi")

		return filepath.Walk(r.media, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() {
				return err
			}
			var src string
			switch strings.ToLower(info.Name()) {
			case "bootx64.efi", "bootia32.efi", "bootaa64.efi", "bootmgfw.efi":
				src = bootmgfw
			case "bootmgr.efi":
				src = bootmgr
			default:
				return nil
			}
			if _, statErr := os.Stat(src); statErr != nil {
				return nil
			}
			if err := replaceFile(src, path); err != nil {
				return err
			}
			rel, _ := filepath.Rel(r.media, path)
			fmt.Printf("  %s\n", rel)
			return nil
		})
	})
}

// firstBootDir is where Setup lands the staged updates on the new system:
// $OEM$\$1 is copied to the root of the system drive.
const firstBootDir = `Kintsugi\Updates`

// stageFirstBoot carries packages that cannot be applied offline onto the
// medium, with the script that installs them online.
//
// Setup copies sources\$OEM$ onto the new system before first sign-in and
// runs $OEM$\$$\Setup\Scripts\SetupComplete.cmd as SYSTEM. The script uses
// DISM rather than wusa because wusa needs the Windows Update service, which
// a tuned image may have disabled; DISM installs the cab inside the .msu with
// no service dependency. It never restarts: the update finishes on the first
// restart after sign-in, and a restart from SetupComplete would cut Setup short.
func (r *run) stageFirstBoot(pkgs []catalog.Package) error {
	oem := filepath.Join(r.media, "sources", "$OEM$")
	dir := filepath.Join(oem, "$1", firstBootDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}

	var script strings.Builder
	script.WriteString("@echo off\r\n")
	script.WriteString("rem Written by Kintsugi. Installs, on the running system, updates that\r\n")
	script.WriteString("rem cannot be applied to an offline image. Called from SetupComplete.cmd.\r\n")
	script.WriteString("set HERE=%~dp0\r\n")
	script.WriteString("set LOG=%WINDIR%\\Setup\\Scripts\\kintsugi-updates.log\r\n")
	script.WriteString("echo %DATE% %TIME% start >> \"%LOG%\"\r\n")
	for _, p := range pkgs {
		if err := copyFile(filepath.Join(r.pkgDir, p.Filename), filepath.Join(dir, p.Filename)); err != nil {
			return err
		}
		fmt.Printf("  %s (%s) -> $OEM$\\$1\\%s\n", p.KB, p.Kind, firstBootDir)

		// Each .msu holds the package cab beside WSUSSCAN.cab and metadata;
		// only the cab named for the KB is installed.
		fmt.Fprintf(&script, "rem %s (%s)\r\n", p.KB, p.Kind)
		fmt.Fprintf(&script, "mkdir \"%%HERE%%%s\" 2>nul\r\n", p.KB)
		fmt.Fprintf(&script, "expand.exe -F:*%s*.cab \"%%HERE%%%s\" \"%%HERE%%%s\" >> \"%%LOG%%\" 2>&1\r\n", p.KB, p.Filename, p.KB)
		fmt.Fprintf(&script, "for %%%%C in (\"%%HERE%%%s\\*%s*.cab\") do dism.exe /English /Online /Add-Package /PackagePath:\"%%%%C\" /Quiet /NoRestart >> \"%%LOG%%\" 2>&1\r\n", p.KB, p.KB)
		// 3010 is success with a restart pending, which is the expected outcome.
		fmt.Fprintf(&script, "echo %s exit %%ERRORLEVEL%% >> \"%%LOG%%\"\r\n", p.KB)
		fmt.Fprintf(&script, "rmdir /s /q \"%%HERE%%%s\"\r\n", p.KB)
		fmt.Fprintf(&script, "del /q \"%%HERE%%%s\"\r\n", p.Filename)
	}
	script.WriteString("echo %DATE% %TIME% done >> \"%LOG%\"\r\n")
	if err := os.WriteFile(filepath.Join(dir, "install.cmd"), []byte(script.String()), 0o644); err != nil {
		return err
	}

	// A profile may bring its own SetupComplete.cmd, which must call
	// install.cmd too. Without one, this minimal one is all that runs.
	setupComplete := filepath.Join(oem, "$$", "Setup", "Scripts", "SetupComplete.cmd")
	if _, err := os.Stat(setupComplete); err == nil {
		fmt.Printf("  SetupComplete.cmd already on the medium; it must call %%SystemDrive%%\\%s\\install.cmd\n", firstBootDir)
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(setupComplete), 0o755); err != nil {
		return err
	}
	body := "@echo off\r\nrem Written by Kintsugi.\r\nif exist \"%SystemDrive%\\" + firstBootDir + "\\install.cmd\" call \"%SystemDrive%\\" + firstBootDir + "\\install.cmd\"\r\nexit /b 0\r\n"
	return os.WriteFile(setupComplete, []byte(body), 0o644)
}

func (r *run) buildISO() error {
	if r.tc.OscdimgPath == "" {
		return fmt.Errorf("oscdimg.exe not found: install the Windows ADK Deployment Tools")
	}
	if r.outISO == "" {
		return fmt.Errorf("-out is required for the iso phase")
	}

	etfs := filepath.Join(r.media, "boot", "etfsboot.com")
	efisys := filepath.Join(r.media, "efi", "microsoft", "boot", "efisys.bin")
	for _, f := range []string{etfs, efisys} {
		if _, err := os.Stat(f); err != nil {
			return fmt.Errorf("boot file missing: %s", f)
		}
	}

	// Both boot entries are supplied so the image boots on BIOS and UEFI alike.
	// Dropping either silently produces media that fails on half the machines
	// it is used on.
	bootdata := fmt.Sprintf("2#p0,e,b%s#pEF,e,b%s", etfs, efisys)

	return r.do("build ISO with oscdimg", func() error {
		cmd := exec.CommandContext(r.ctx, r.tc.OscdimgPath,
			"-m", "-o", "-u2", "-udfver102",
			"-bootdata:"+bootdata,
			r.media, r.outISO)
		out, err := cmd.CombinedOutput()
		fmt.Printf("%s\n", strings.TrimSpace(string(out)))
		if err != nil {
			return err
		}
		info, err := os.Stat(r.outISO)
		if err != nil {
			return err
		}
		fmt.Printf("  %.2f GB  %s\n", float64(info.Size())/(1<<30), r.outISO)
		return nil
	})
}

// ---------- helpers ----------

func (r *run) do(name string, fn func() error) error {
	r.step++
	fmt.Printf("\n=== %d. %s ===\n", r.step, name)
	start := time.Now()
	if err := fn(); err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	fmt.Printf("\n  done in %s\n", time.Since(start).Round(time.Second))
	return nil
}

func (r *run) opts(stage string) dism.Options {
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

// packagesFor returns the catalog packages that target one image, in the order
// the catalog says to apply them.
//
// The ordering lives in the data rather than here on purpose: a checkpoint
// chain, a one-time servicing stack prerequisite and a plain combined update
// are three different shapes, and all three are just a sorted list from this
// side.
func (r *run) packagesFor(target string) []catalog.Package {
	var out []catalog.Package
	for _, p := range r.edition.PackagesFor(r.arch) {
		if !p.Populated {
			continue
		}
		if slices.Contains(p.Targets, target) {
			out = append(out, p)
		}
	}
	return out
}

// pass names one traversal of the package list over an image. The main OS is
// traversed twice and the distinction between those two is what decides where
// a package lands, so it is named rather than passed as a bare bool.
type pass int

const (
	// passFull applies everything targeting the image. WinRE is serviced in
	// one go, so it gets this.
	passFull pass = iota

	// passServicing is the first of the two passes over the main OS: only the
	// packages worth repeating, so a combined SSU+LCU can install its
	// servicing-stack half and then use it.
	passServicing

	// passFinal is the second pass, and the only one that carries packages
	// which must land after the cumulative update rather than beside it.
	passFinal
)

// includes reports whether a kind participates in this pass. Dynamic Updates
// are applied once by definition and never repeat.
func (p pass) includes(k catalog.PackageKind) bool {
	if k == catalog.KindSafeOSDU {
		return p == passFull
	}
	if p == passServicing {
		return k.AppliesInSSUPass()
	}
	return true
}

// hostPathBuild is the build whose cumulative updates must never be applied
// offline. See catalog.TargetFirstBoot.
const hostPathBuild = 10240

// applyPackages applies every package targeting an image, in catalog order.
func (r *run) applyPackages(target, imageDir string, ps pass, stage string) error {
	pkgs := r.packagesFor(target)
	if len(pkgs) == 0 {
		return fmt.Errorf("no packages target %s", target)
	}

	for _, p := range pkgs {
		if !ps.includes(p.Kind) {
			continue
		}
		// Companions are never applied on their own. DISM finds them in the
		// folder beside the target cumulative update and installs them as the
		// chain requires; applying a checkpoint directly fails with 0x80070228,
		// since it is a UUP package rather than a normal one.
		if p.ApplyMethod == "companion" {
			fmt.Printf("\n  %s (%s) staged beside the update\n", p.KB, p.Kind)
			continue
		}

		// The catalog already routes these to first boot. This holds even if a
		// catalog does not, because the failure mode is writing to the host.
		if p.Kind == catalog.KindLCU && r.edition.Build == hostPathBuild {
			return fmt.Errorf("%s: a %d cumulative update cannot be applied offline; its servicing stack resolves SSShim.dll against the host's System32 (target it at %s)",
				p.KB, hostPathBuild, catalog.TargetFirstBoot)
		}

		path := filepath.Join(r.pkgDir, p.Filename)
		if p.Kind == catalog.KindLCU && r.cuDir != "" {
			// Applied from the staging folder so DISM can see the companions.
			path = filepath.Join(r.cuDir, p.Filename)
		}
		if _, err := os.Stat(path); err != nil {
			return fmt.Errorf("%s (%s) not found: %w", p.KB, p.Kind, err)
		}
		fmt.Printf("\n  applying %s (%s)\n", p.KB, p.Kind)
		if err := r.addPackage(imageDir, path, r.opts(stage)); err != nil {
			return fmt.Errorf("%s (%s): %w", p.KB, p.Kind, err)
		}
	}
	return nil
}

// stageCUFolder builds the folder DISM reads the checkpoint chain from.
//
// Microsoft is explicit that only the target cumulative update and its
// checkpoints may live there, so it cannot simply be the package directory,
// which also holds the Dynamic Updates. The files are copied once and reused
// for every image.
func (r *run) stageCUFolder() error {
	var lcu catalog.Package
	var companions []catalog.Package
	for _, p := range r.edition.PackagesFor(r.arch) {
		switch {
		case p.ApplyMethod == "companion":
			companions = append(companions, p)
		case p.Kind == catalog.KindLCU:
			lcu = p
		}
	}
	if len(companions) == 0 {
		// Nothing to chain; the package directory is used directly.
		return nil
	}
	if lcu.Filename == "" {
		return fmt.Errorf("edition declares companion packages but no cumulative update to pair them with")
	}

	r.cuDir = filepath.Join(r.work, "cu")
	if err := os.MkdirAll(r.cuDir, 0o755); err != nil {
		return err
	}
	for _, p := range append(companions, lcu) {
		dst := filepath.Join(r.cuDir, p.Filename)
		if info, err := os.Stat(dst); err == nil && info.Size() == p.SizeBytes {
			continue
		}
		fmt.Printf("  staging %s (%.2f GB)\n", p.KB, float64(p.SizeBytes)/(1<<30))
		if err := copyFile(filepath.Join(r.pkgDir, p.Filename), dst); err != nil {
			return err
		}
	}
	return nil
}

// addPackage applies one package, retrying once if the image asks for the newer
// servicing stack that this very package just installed.
//
// A combined SSU+LCU is two packages in one file. When the image's stack is
// older than the update expects, the first attempt installs the stack half and
// stops, reporting 0x800F0823 and advising a retry; the second finds what it
// needed. One retry is the right number: a third would mean something else is
// wrong, and looping would hide it.
func (r *run) addPackage(imageDir, pkgPath string, opts dism.Options) error {
	opts.Path = r.tc.DISMPath
	opts.Args = []string{"/Image:" + imageDir, "/Add-Package", "/PackagePath:" + pkgPath}

	res, err := runTolerant(r.ctx, opts)
	if err != nil && res.HasCode(dism.CodeNewServicingStackRequired) {
		fmt.Printf("\n  servicing stack updated by this package; retrying\n")
		res, err = runTolerant(r.ctx, opts)
	}
	if err != nil {
		return err
	}
	if len(res.Errors) > 0 {
		fmt.Printf("\n  note: dism reported %s but exited cleanly\n", res.Errors[0].Raw)
	}
	return nil
}

// deferMinBuild is the first build whose servicing stack accepts /Defer
// beside /ResetBase. Measured on 10240: DISM rejects it with error 87, "The
// defer option is not recognized in this context". It is the image's own
// stack that parses the option, so a newer DISM on the host does not help.
const deferMinBuild = 14393

func (r *run) cleanup(imageDir string, resetBase bool, opts dism.Options) error {
	args := []string{"/Image:" + imageDir, "/Cleanup-Image", "/StartComponentCleanup"}
	if resetBase {
		args = append(args, "/ResetBase")
		if r.edition.Build >= deferMinBuild {
			args = append(args, "/Defer")
		}
	}
	opts.Path = r.tc.DISMPath
	opts.Args = args
	_, err := runTolerant(r.ctx, opts)
	return err
}

func (r *run) export(src string, index int, dst string, opts dism.Options) error {
	opts.Path = r.tc.DISMPath
	opts.Args = []string{
		"/Export-Image",
		"/SourceImageFile:" + src,
		fmt.Sprintf("/SourceIndex:%d", index),
		"/DestinationImageFile:" + dst,
	}
	_, err := runTolerant(r.ctx, opts)
	if err != nil {
		return err
	}
	if info, statErr := os.Stat(dst); statErr == nil {
		fmt.Printf("\n  %.2f GB\n", float64(info.Size())/(1<<30))
	}
	return nil
}

// runTolerant reports a tolerated failure rather than treating it as fatal.
func runTolerant(ctx context.Context, opts dism.Options) (dism.Result, error) {
	res, err := dism.Run(ctx, opts)
	if err != nil && errors.Is(err, dism.ErrToleratedFailure) {
		fmt.Printf("\n  tolerated: %v\n", err)
		return res, nil
	}
	return res, err
}

func (r *run) verifyClean() {
	orphans, err := dism.ListOrphans(context.Background(), r.tc.DISMPath)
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

	if _, err := out.ReadFrom(in); err != nil {
		return err
	}
	return out.Sync()
}

// replaceFile overwrites dst with src, clearing the read-only attribute that
// files extracted from an ISO carry.
func replaceFile(src, dst string) error {
	if info, err := os.Stat(dst); err == nil && info.Mode()&0o200 == 0 {
		if err := os.Chmod(dst, 0o644); err != nil {
			return err
		}
	}
	return copyFile(src, dst)
}

// describeIndex names the edition an index actually holds, so a run that is
// about to service the wrong one is visible in the first three lines of output
// rather than in the support window of the installed system.
func describeIndex(img catalog.Image, index int) string {
	for _, c := range img.Contents {
		if c.Index == index {
			return c.Name
		}
	}
	return "unknown edition"
}

func orNone(s string) string {
	if s == "" {
		return "not found"
	}
	return s
}

func keys(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for _, k := range []string{"install", "boot", "media", "iso"} {
		if m[k] {
			out = append(out, k)
		}
	}
	return out
}
