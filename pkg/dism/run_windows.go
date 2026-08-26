//go:build windows

package dism

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"time"
)

// Error codes the pipeline tolerates by design. These are the only two, and
// both come from Microsoft's own servicing procedure rather than from us
// deciding a failure looks survivable.
const (
	// CodeCombinedCUOnWinPE is ERROR_MOD_NOT_FOUND, raised when a combined
	// cumulative update is added to WinRE or WinPE.
	//
	// The name explains it: those are minimal environments, missing DLLs that
	// the combined package tries to invoke. Nothing is actually broken, which is
	// why Microsoft documents it as benign and their own script catches this
	// exact code and continues. Whether it fires depends on the package, the
	// image index and the ADK version, so its absence in a run is normal and not
	// evidence the handling is unnecessary.
	CodeCombinedCUOnWinPE uint32 = 0x8007007e

	// CodePendingOperations is CBS_E_PENDING during main-OS cleanup, raised
	// when an earlier step queued work that needs a boot. Warn and continue.
	CodePendingOperations uint32 = 0x800F0806

	// CodeNewServicingStackRequired means a combined package installed its
	// servicing-stack half and now needs that newer stack to install the rest.
	//
	// This one is retried rather than tolerated, which is a different thing.
	// DISM's own message is "Try the command again", and the second attempt
	// succeeds because the stack it was waiting for is the one the first
	// attempt installed. Observed applying an August 2026 cumulative update to
	// LTSC 2021 media from November 2021: the wider the gap between image and
	// update, the more likely this is.
	CodeNewServicingStackRequired uint32 = 0x800F0823
)

// defaultThrottle keeps progress updates at a rate a terminal can render.
const defaultThrottle = 100 * time.Millisecond

// ErrToleratedFailure reports that a command failed with a code the pipeline
// deliberately ignores. It is returned so callers must decide consciously
// rather than having the failure silently disappear.
var ErrToleratedFailure = errors.New("dism reported a tolerated error")

// Options configures one DISM invocation.
type Options struct {
	// Path to dism.exe. Use pkg/iso.Detect to choose between the system copy
	// and the newer one in the ADK.
	Path string

	// Args are the DISM arguments. /English is prepended automatically and
	// must not be included here.
	Args []string

	// OnProgress receives throttled progress updates. It may be nil.
	OnProgress func(Progress)

	// RawLog receives DISM's output verbatim, one line per write. This is the
	// stage log a bug report is built from, so it is written unfiltered.
	RawLog io.Writer

	// Tolerate lists error codes that should not be treated as failures.
	// Pass the documented constants; do not invent entries.
	Tolerate []uint32
}

// Run executes one DISM command and returns what the parser observed.
//
// Success is decided by the process exit code and nothing else. The output is
// used to drive the UI and to recognise which error occurred, never to conclude
// that a command worked: DISM prints "The operation completed successfully."
// often enough to be tempting and not reliably enough to be trusted.
//
// When the command fails with a code listed in Tolerate, the returned error
// wraps ErrToleratedFailure so a caller can log a warning and continue.
func Run(ctx context.Context, opts Options) (Result, error) {
	if opts.Path == "" {
		return Result{}, errors.New("dism path is empty")
	}

	// /English pins the output language, and with it the decimal separator the
	// progress parser depends on.
	args := append([]string{"/English"}, opts.Args...)

	cmd := exec.CommandContext(ctx, opts.Path, args...)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, fmt.Errorf("stdout pipe: %w", err)
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return Result{}, fmt.Errorf("start dism: %w", err)
	}

	parser := &Parser{
		OnProgress: opts.OnProgress,
		Throttle:   defaultThrottle,
	}
	if opts.RawLog != nil {
		parser.Raw = func(line string) {
			// Errors writing the log must not abort servicing; a lost log line
			// is a smaller problem than a half-serviced image.
			fmt.Fprintln(opts.RawLog, line)
		}
	}

	// Parse drains the pipe, which must happen before Wait so DISM never blocks
	// on a full buffer during a long operation.
	result, parseErr := parser.Parse(stdout)
	waitErr := cmd.Wait()

	if parseErr != nil {
		return result, fmt.Errorf("read dism output: %w", parseErr)
	}

	if waitErr == nil {
		return result, nil
	}

	var exitErr *exec.ExitError
	if !errors.As(waitErr, &exitErr) {
		return result, fmt.Errorf("dism: %w", waitErr)
	}

	code := uint32(exitErr.ExitCode())
	if opts.tolerates(code) || result.toleratedBy(opts.Tolerate) {
		return result, fmt.Errorf("%w: exit %d (%s)", ErrToleratedFailure, exitErr.ExitCode(), describe(code, result))
	}

	return result, fmt.Errorf("dism failed: exit %d (%s)", exitErr.ExitCode(), describe(code, result))
}

func (o Options) tolerates(code uint32) bool {
	return slices.Contains(o.Tolerate, code)
}

// toleratedBy reports whether every error the parser saw is tolerated, and that
// it saw at least one. DISM's exit status and the code it prints do not always
// agree, so both are checked.
func (r Result) toleratedBy(tolerate []uint32) bool {
	if len(r.Errors) == 0 {
		return false
	}
	for _, e := range r.Errors {
		if !slices.Contains(tolerate, e.Code) {
			return false
		}
	}
	return true
}

// describe builds a short explanation from whatever DISM revealed.
//
// Error codes are shown exactly as DISM printed them, decimal or hex. A user
// searching for the failure will search for what they saw on screen, and
// helpfully converting 740 into 0x000002E4 makes that harder, not easier.
func describe(exitCode uint32, r Result) string {
	if len(r.Errors) > 0 {
		if r.Description != "" {
			return fmt.Sprintf("reported error %s during %q", r.Errors[0].Raw, r.Description)
		}
		return fmt.Sprintf("reported error %s", r.Errors[0].Raw)
	}
	if r.Description != "" {
		return fmt.Sprintf("failed during %q", r.Description)
	}
	return fmt.Sprintf("code %d", exitCode)
}
