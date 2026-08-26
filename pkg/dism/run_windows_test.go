//go:build windows

package dism

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fakeDISM writes a batch file that prints the given output and exits with the
// given code, so the tolerance logic can be exercised without waiting for DISM
// to produce a condition it may never produce.
//
// This exists because the two tolerated codes have never appeared in any real
// run. Handling that never executes is handling that was never checked, and the
// point of tolerating a failure is to keep going — which is exactly the
// behaviour worth being sure of before someone's build depends on it.
func fakeDISM(t *testing.T, output string, exitCode int) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fakedism.cmd")
	script := "@echo off\r\n"
	script += "echo " + output + "\r\n"
	script += "exit /b " + itoa(exitCode) + "\r\n"
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	if neg {
		return "-" + string(b)
	}
	return string(b)
}

// TestToleratedCodeIsReportedNotFatal covers both documented tolerances. Neither
// has ever been observed in a real run, so this is the only thing standing
// between the handling and it being wrong.
func TestToleratedCodeIsReportedNotFatal(t *testing.T) {
	cases := []struct {
		name string
		code uint32
	}{
		{"combined CU on WinPE", CodeCombinedCUOnWinPE},
		{"pending operations during cleanup", CodePendingOperations},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// DISM reports the code on stdout and exits non-zero. The exit
			// status it uses is the HRESULT truncated, which is negative as a
			// signed int; the parser reads the printed code either way.
			path := fakeDISM(t, "Error: 0x"+hex(tc.code), 1)

			res, err := Run(context.Background(), Options{
				Path:     path,
				Tolerate: []uint32{tc.code},
			})

			if err == nil {
				t.Fatal("a tolerated failure must still be reported, not silently swallowed")
			}
			if !errors.Is(err, ErrToleratedFailure) {
				t.Fatalf("expected ErrToleratedFailure, got: %v", err)
			}
			if !res.HasCode(tc.code) {
				t.Errorf("parser did not record the code: %+v", res.Errors)
			}
		})
	}
}

// TestUntoleratedCodeStaysFatal is the other half: tolerating one code must not
// soften any other.
func TestUntoleratedCodeStaysFatal(t *testing.T) {
	path := fakeDISM(t, "Error: 0x800f081e", 1)

	_, err := Run(context.Background(), Options{
		Path:     path,
		Tolerate: []uint32{CodeCombinedCUOnWinPE},
	})
	if err == nil {
		t.Fatal("an untolerated failure must be an error")
	}
	if errors.Is(err, ErrToleratedFailure) {
		t.Error("an unrelated code must not be treated as tolerated")
	}
}

// TestCleanExitIsNotTolerated guards against the tolerance list turning a
// success into a warning.
func TestCleanExitIsNotTolerated(t *testing.T) {
	path := fakeDISM(t, "The operation completed successfully.", 0)

	res, err := Run(context.Background(), Options{
		Path:     path,
		Tolerate: []uint32{CodeCombinedCUOnWinPE, CodePendingOperations},
	})
	if err != nil {
		t.Fatalf("a clean run must not produce an error: %v", err)
	}
	if len(res.Errors) != 0 {
		t.Errorf("clean run reported errors: %+v", res.Errors)
	}
}

func hex(n uint32) string {
	const digits = "0123456789abcdef"
	var b [8]byte
	for i := 7; i >= 0; i-- {
		b[i] = digits[n&0xF]
		n >>= 4
	}
	return string(b[:])
}
