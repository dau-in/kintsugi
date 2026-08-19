//go:build windows

package dism

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
)

// Mounts tracks every image this process has mounted, so an abort can undo them
// in the right order.
//
// The ordering rule is the whole point. winre.wim lives inside install.wim, so
// it is mounted second and must be unmounted first; releasing the outer image
// while something is still mounted inside it leaves the mount table wedged in a
// way that needs `dism /Cleanup-Wim` and sometimes a reboot to clear. Undoing in
// reverse order of mounting gets this right without anyone having to remember
// the nesting.
type Mounts struct {
	dismPath string

	mu     sync.Mutex
	active []mount
}

type mount struct {
	wimPath  string
	index    int
	mountDir string
}

// NewMounts creates a tracker bound to a particular dism.exe.
func NewMounts(dismPath string) *Mounts {
	return &Mounts{dismPath: dismPath}
}

// Mount mounts one index of a WIM at mountDir, creating the directory if
// needed, and records it for later release.
func (m *Mounts) Mount(ctx context.Context, wimPath string, index int, mountDir string, opts Options) error {
	if err := os.MkdirAll(mountDir, 0o755); err != nil {
		return fmt.Errorf("create mount directory: %w", err)
	}

	opts.Path = m.dismPath
	opts.Args = []string{
		"/Mount-Wim",
		"/WimFile:" + wimPath,
		fmt.Sprintf("/Index:%d", index),
		"/MountDir:" + mountDir,
	}

	if _, err := Run(ctx, opts); err != nil {
		return fmt.Errorf("mount %s index %d: %w", wimPath, index, err)
	}

	m.mu.Lock()
	m.active = append(m.active, mount{wimPath: wimPath, index: index, mountDir: mountDir})
	m.mu.Unlock()
	return nil
}

// Unmount releases a mount, saving or discarding changes.
//
// Saving is the slow path: DISM rewrites the image, which on a serviced main OS
// takes minutes. Discarding is what an abort uses.
func (m *Mounts) Unmount(ctx context.Context, mountDir string, save bool, opts Options) error {
	action := "/Discard"
	if save {
		action = "/Commit"
	}

	opts.Path = m.dismPath
	opts.Args = []string{"/Unmount-Wim", "/MountDir:" + mountDir, action}

	_, err := Run(ctx, opts)

	// Drop the record whatever happened. A failed unmount stays in DISM's own
	// mount table, and retrying it from here would only repeat the failure;
	// CleanupOrphans is the tool for that.
	m.forget(mountDir)

	if err != nil {
		return fmt.Errorf("unmount %s: %w", mountDir, err)
	}
	return nil
}

func (m *Mounts) forget(mountDir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	kept := m.active[:0]
	for _, mo := range m.active {
		if mo.mountDir != mountDir {
			kept = append(kept, mo)
		}
	}
	m.active = kept
}

// Active reports the mount directories still held, outermost first.
func (m *Mounts) Active() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.active))
	for i, mo := range m.active {
		out[i] = mo.mountDir
	}
	return out
}

// DiscardAll releases every tracked mount in reverse order of mounting,
// discarding changes. This is what the Signal Guard calls.
//
// It uses a caller-supplied context rather than the cancelled one that triggered
// the abort: unmounting is precisely the work that must still complete after the
// user pressed Ctrl+C. It also continues past failures, because giving up on the
// first error would strand the remaining mounts.
func (m *Mounts) DiscardAll(ctx context.Context, opts Options) []error {
	m.mu.Lock()
	pending := make([]mount, len(m.active))
	copy(pending, m.active)
	m.mu.Unlock()

	var errs []error
	for i := len(pending) - 1; i >= 0; i-- {
		if err := m.Unmount(ctx, pending[i].mountDir, false, opts); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

// Orphan is a mount DISM knows about that this process did not create, or did
// not manage to release.
type Orphan struct {
	MountDir string
	WimPath  string
	Status   string
}

// ListOrphans asks DISM what is currently mounted.
//
// This is how an abort is verified rather than assumed: after DiscardAll, this
// must come back empty. A previous run that was killed outright also shows up
// here, which is why the preflight checks it before starting anything.
func ListOrphans(ctx context.Context, dismPath string) ([]Orphan, error) {
	var lines []string
	_, err := Run(ctx, Options{
		Path: dismPath,
		Args: []string{"/Get-MountedWimInfo"},
		RawLog: writerFunc(func(b []byte) (int, error) {
			lines = append(lines, strings.TrimSpace(string(b)))
			return len(b), nil
		}),
	})
	if err != nil {
		return nil, err
	}

	var out []Orphan
	var cur Orphan
	for _, line := range lines {
		key, value, ok := strings.Cut(line, " : ")
		if !ok {
			continue
		}
		switch strings.TrimSpace(key) {
		case "Mount Dir":
			// A new record starts here; flush whatever came before.
			if cur.MountDir != "" {
				out = append(out, cur)
			}
			cur = Orphan{MountDir: strings.TrimSpace(value)}
		case "Image File":
			cur.WimPath = strings.TrimSpace(value)
		case "Status":
			cur.Status = strings.TrimSpace(value)
		}
	}
	if cur.MountDir != "" {
		out = append(out, cur)
	}

	sort.Slice(out, func(i, j int) bool { return out[i].MountDir < out[j].MountDir })
	return out, nil
}

// CleanupOrphans runs DISM's own repair for a wedged mount table.
//
// This is deliberately separate from DiscardAll: normal aborts unmount cleanly,
// and reaching for the repair tool every time would mask a driver bug behind a
// command that appears to fix it.
func CleanupOrphans(ctx context.Context, dismPath string) error {
	_, err := Run(ctx, Options{Path: dismPath, Args: []string{"/Cleanup-Wim"}})
	return err
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }
