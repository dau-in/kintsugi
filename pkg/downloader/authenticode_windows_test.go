//go:build windows

package downloader

import (
	"os"
	"path/filepath"
	"testing"
)

// TestVerifySignatureAcceptsSystemBinary checks the binding against a file
// that is definitely signed by Microsoft. Using a real system binary rather
// than a fixture means this test also catches a broken struct layout, which is
// the most likely way the WinVerifyTrust call goes wrong.
func TestVerifySignatureAcceptsSystemBinary(t *testing.T) {
	signed := filepath.Join(os.Getenv("SystemRoot"), "System32", "kernel32.dll")
	if _, err := os.Stat(signed); err != nil {
		t.Skipf("system binary not available: %v", err)
	}

	if err := VerifySignature(signed); err != nil {
		t.Errorf("a Microsoft-signed system binary must verify, got: %v", err)
	}
}

func TestVerifySignatureRejectsUnsigned(t *testing.T) {
	path := filepath.Join(t.TempDir(), "unsigned.msu")
	if err := os.WriteFile(path, []byte("not a signed package"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := VerifySignature(path); err == nil {
		t.Error("an unsigned file must be rejected: this is the check that catches substitution")
	}
}

func TestVerifySignatureRejectsMissingFile(t *testing.T) {
	if err := VerifySignature(filepath.Join(t.TempDir(), "absent.msu")); err == nil {
		t.Error("a missing file must be an error, not a silent pass")
	}
}
