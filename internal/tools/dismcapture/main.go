//go:build windows

// Command dismcapture records raw dism.exe output to use as parser fixtures.
//
// The parser in pkg/dism is tested against these captures rather than against
// a live DISM, so the test suite stays fast, offline and runnable without
// administrator rights. Capturing has to happen once, on a real system, by
// someone elevated.
//
// Run it from an elevated terminal:
//
//	go run ./internal/tools/dismcapture -out pkg/dism/testdata
//
// It works on a throwaway image it builds itself: a few megabytes of files
// captured into a WIM, then mounted and discarded. Nothing on the system is
// modified.
//
// Output is written byte for byte as DISM produced it. That matters more than
// it sounds: DISM draws progress with carriage returns rather than newlines,
// and any "helpful" line processing here would destroy the exact detail the
// fixtures exist to preserve.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

func main() {
	out := flag.String("out", filepath.Join("pkg", "dism", "testdata"), "directory to write fixtures into")
	keep := flag.Bool("keep", false, "keep the scratch directory for inspection")
	flag.Parse()

	if err := run(*out, *keep); err != nil {
		fmt.Fprintf(os.Stderr, "\nfailed: %v\n", err)
		os.Exit(1)
	}
}

func run(outDir string, keep bool) error {
	if !isElevated() {
		return fmt.Errorf("this must run from an elevated terminal: DISM cannot mount images otherwise")
	}

	dism, err := exec.LookPath("dism.exe")
	if err != nil {
		return fmt.Errorf("dism.exe not found: %w", err)
	}
	fmt.Printf("using %s\n", dism)

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("create output directory: %w", err)
	}

	scratch, err := os.MkdirTemp("", "kintsugi-dismcapture-*")
	if err != nil {
		return fmt.Errorf("create scratch directory: %w", err)
	}
	if !keep {
		defer os.RemoveAll(scratch)
	} else {
		fmt.Printf("scratch kept at %s\n", scratch)
	}

	source := filepath.Join(scratch, "source")
	mount := filepath.Join(scratch, "mount")
	wim := filepath.Join(scratch, "sample.wim")
	for _, d := range []string{source, mount} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}

	// Enough files that capture and mount take long enough to emit a real
	// progress sequence rather than jumping straight to 100%.
	if err := seed(source); err != nil {
		return fmt.Errorf("seed source tree: %w", err)
	}

	c := capturer{dism: dism, outDir: outDir}

	// Every invocation carries /English. Without it DISM localizes its output
	// and the decimal separator changes, which would make these fixtures
	// describe one machine's locale instead of DISM's actual behaviour.
	c.capture("capture-image", "/Capture-Image",
		"/ImageFile:"+wim, "/CaptureDir:"+source, "/Name:KintsugiSample", "/Compress:fast")

	c.capture("get-wiminfo", "/Get-WimInfo", "/WimFile:"+wim)

	c.capture("mount-wim", "/Mount-Wim", "/WimFile:"+wim, "/Index:1", "/MountDir:"+mount)

	// A package that does not exist: the cheapest way to record what a failing
	// DISM run looks like, including the 0x error code the driver must read.
	c.capture("add-package-missing", "/Image:"+mount,
		"/Add-Package", "/PackagePath:"+filepath.Join(scratch, "does-not-exist.msu"))

	// Component cleanup against a synthetic image. Whether this succeeds or
	// fails, the output is worth keeping: the pipeline runs this step for real.
	c.capture("cleanup-image", "/Image:"+mount, "/Cleanup-Image", "/StartComponentCleanup")

	c.capture("unmount-discard", "/Unmount-Wim", "/MountDir:"+mount, "/Discard")

	// Confirms the mount table is clean, and doubles as a fixture for the
	// Signal Guard, which parses exactly this to detect orphaned mounts.
	c.capture("get-mountedwiminfo", "/Get-MountedWimInfo")

	fmt.Printf("\n%d fixtures written to %s\n", c.written, outDir)
	if c.failed > 0 {
		fmt.Printf("%d command(s) returned a non-zero exit code; their output was captured anyway\n", c.failed)
	}
	return nil
}

type capturer struct {
	dism    string
	outDir  string
	written int
	failed  int
}

// capture runs one DISM command and stores its raw output alongside the exit
// code, which is the authoritative success signal.
func (c *capturer) capture(name string, args ...string) {
	args = append([]string{"/English"}, args...)

	fmt.Printf("  %-22s ", name)

	cmd := exec.Command(c.dism, args...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		fmt.Printf("pipe error: %v\n", err)
		return
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		fmt.Printf("start error: %v\n", err)
		return
	}

	raw, readErr := io.ReadAll(stdout)
	waitErr := cmd.Wait()

	exitCode := 0
	if ee, ok := waitErr.(*exec.ExitError); ok {
		exitCode = ee.ExitCode()
	} else if waitErr != nil {
		exitCode = -1
	}
	if exitCode != 0 {
		c.failed++
	}

	path := filepath.Join(c.outDir, name+".txt")
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		fmt.Printf("write error: %v\n", err)
		return
	}
	// The exit code lives beside the capture because the driver must never
	// infer success from the text.
	meta := fmt.Sprintf("command: dism.exe %s\nexit_code: %d\n", strings.Join(args, " "), exitCode)
	if err := os.WriteFile(filepath.Join(c.outDir, name+".meta"), []byte(meta), 0o644); err != nil {
		fmt.Printf("write meta error: %v\n", err)
		return
	}
	c.written++

	cr := strings.Count(string(raw), "\r")
	lf := strings.Count(string(raw), "\n")
	fmt.Printf("exit=%-4d %6d bytes  CR=%-5d LF=%-4d", exitCode, len(raw), cr, lf)
	if readErr != nil {
		fmt.Printf("  (read: %v)", readErr)
	}
	fmt.Println()
}

// seed writes files with incompressible content so capture does real work.
func seed(dir string) error {
	for i := 0; i < 24; i++ {
		sub := filepath.Join(dir, fmt.Sprintf("dir%02d", i))
		if err := os.MkdirAll(sub, 0o755); err != nil {
			return err
		}
		for j := 0; j < 8; j++ {
			buf := make([]byte, 512*1024)
			seedValue := byte(i*8 + j)
			for k := range buf {
				buf[k] = seedValue + byte(k*31)
			}
			if err := os.WriteFile(filepath.Join(sub, fmt.Sprintf("file%02d.bin", j)), buf, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}

// isElevated reports whether the process is running with an elevated token.
//
// This asks Windows directly rather than probing for a side effect. An earlier
// version tried to open a raw physical drive handle, which reported "not
// elevated" even under UAC elevation and blocked the tool from running at all.
func isElevated() bool {
	var token syscall.Token
	proc, err := syscall.GetCurrentProcess()
	if err != nil {
		return false
	}
	if err := syscall.OpenProcessToken(proc, syscall.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()

	// TOKEN_ELEVATION is a single DWORD: non-zero when the token is elevated.
	var elevated uint32
	var returned uint32
	err = syscall.GetTokenInformation(
		token,
		tokenElevation,
		(*byte)(unsafe.Pointer(&elevated)),
		uint32(unsafe.Sizeof(elevated)),
		&returned,
	)
	if err != nil {
		return false
	}
	return elevated != 0
}

// tokenElevation is TOKEN_INFORMATION_CLASS.TokenElevation, which the syscall
// package does not export.
const tokenElevation = 20
