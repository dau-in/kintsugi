//go:build !windows

package dism

import (
	"context"
	"errors"
)

// ErrUnsupported is returned on platforms without DISM.
//
// Linux support is limited to downloading and inspecting images (DESIGN.md
// §11). Servicing depends on the Windows servicing stack, so this fails closed
// rather than pretending to work.
var ErrUnsupported = errors.New("DISM servicing requires Windows")

// Options is defined on every platform so callers compile everywhere; only Run
// is unavailable.
type Options struct {
	Path       string
	Args       []string
	OnProgress func(Progress)
	RawLog     interface{ Write([]byte) (int, error) }
	Tolerate   []uint32
}

// Run always fails on non-Windows platforms.
func Run(ctx context.Context, opts Options) (Result, error) {
	return Result{}, ErrUnsupported
}
