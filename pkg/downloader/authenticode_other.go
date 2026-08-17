//go:build !windows

package downloader

import "errors"

// ErrSignatureUnsupported is returned when Authenticode verification is
// requested on a platform that cannot perform it.
//
// This is not a soft failure to be logged and ignored. On Linux the tool is
// limited to downloading and inspecting images (see DESIGN.md §11), and any
// path that would inject an unverified package must refuse rather than
// continue without this check.
var ErrSignatureUnsupported = errors.New("Authenticode verification requires Windows")

// VerifySignature always fails on non-Windows platforms.
func VerifySignature(path string) error {
	return ErrSignatureUnsupported
}
