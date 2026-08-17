//go:build !windows

package iso

import "errors"

// ErrUnsupported is returned on platforms where the servicing toolchain does
// not exist. Linux is supported for downloading and inspecting images only
// (DESIGN.md §11); rebuilding an ISO is not part of that.
var ErrUnsupported = errors.New("ADK detection requires Windows")

// Detect always fails on non-Windows platforms.
func Detect() (Toolchain, error) {
	return Toolchain{}, ErrUnsupported
}

// RequireOscdimg always fails on non-Windows platforms.
func RequireOscdimg() (string, error) {
	return "", ErrUnsupported
}
