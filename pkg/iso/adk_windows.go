//go:build windows

package iso

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"unsafe"

	"github.com/dau-in/kintsugi/internal/winver"
)

var (
	advapi32             = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW    = advapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW = advapi32.NewProc("RegQueryValueExW")
	procRegCloseKey      = advapi32.NewProc("RegCloseKey")
)

const (
	hkeyLocalMachine = 0x80000002
	keyRead          = 0x20019
	keyWOW6432Key    = 0x0200
	keyWOW6464Key    = 0x0100
	regSZ            = 1
)

// kitsRootKey holds the ADK installation root. The registry is consulted only
// for *where* things are installed; versions always come from the binaries
// themselves.
const kitsRootKey = `SOFTWARE\Microsoft\Windows Kits\Installed Roots`

// oscdimgSubPaths are the locations of oscdimg.exe beneath the kits root,
// most-preferred first. amd64 comes first because that is what the tool
// targets; the x86 copy works too and is kept as a fallback.
var oscdimgSubPaths = []string{
	filepath.Join("Assessment and Deployment Kit", "Deployment Tools", "amd64", "Oscdimg", "oscdimg.exe"),
	filepath.Join("Assessment and Deployment Kit", "Deployment Tools", "x86", "Oscdimg", "oscdimg.exe"),
	filepath.Join("Assessment and Deployment Kit", "Deployment Tools", "arm64", "Oscdimg", "oscdimg.exe"),
}

// Detect locates the external toolchain.
//
// A missing oscdimg is reported through Toolchain rather than as an error:
// the preflight screen needs the whole picture, including which parts are
// fine, not just the first thing that failed.
func Detect() (Toolchain, error) {
	var t Toolchain

	if path, ok := findOscdimg(); ok {
		t.OscdimgPath = path
		// A version that cannot be read is not fatal; the path is what matters.
		if v, err := winver.FileVersion(path); err == nil {
			t.OscdimgVersion = v
		}
	}

	if path, ok := findDISM(); ok {
		t.DISMPath = path
		v, err := winver.FileVersion(path)
		if err != nil {
			return t, err
		}
		t.DISMVersion = v
	}

	return t, nil
}

// RequireOscdimg returns the oscdimg path or an actionable error.
func RequireOscdimg() (string, error) {
	t, err := Detect()
	if err != nil {
		return "", err
	}
	if t.OscdimgPath == "" {
		return "", ErrOscdimgNotFound
	}
	return t.OscdimgPath, nil
}

func findOscdimg() (string, bool) {
	// The registry is the authoritative source, but the ADK can be installed
	// to a custom root, so both registry views are consulted before falling
	// back to the default locations.
	var roots []string
	for _, view := range []uint32{keyWOW6432Key, keyWOW6464Key} {
		if root, err := readKitsRoot(view); err == nil && root != "" {
			roots = append(roots, root)
		}
	}
	roots = append(roots,
		filepath.Join(programFilesX86(), "Windows Kits", "10"),
		filepath.Join(programFiles(), "Windows Kits", "10"),
	)

	seen := make(map[string]bool, len(roots))
	for _, root := range roots {
		if root == "" || seen[root] {
			continue
		}
		seen[root] = true

		for _, sub := range oscdimgSubPaths {
			candidate := filepath.Join(root, sub)
			if isFile(candidate) {
				return candidate, true
			}
		}
	}

	// Last resort: a user who placed it on PATH deliberately.
	if path, err := exec.LookPath("oscdimg.exe"); err == nil {
		return path, true
	}
	return "", false
}

// findDISM prefers the ADK's copy when present, because it is newer than the
// one in System32 and can service newer target builds.
func findDISM() (string, bool) {
	if root, err := readKitsRoot(keyWOW6432Key); err == nil && root != "" {
		candidate := filepath.Join(root, "Assessment and Deployment Kit",
			"Deployment Tools", "amd64", "DISM", "dism.exe")
		if isFile(candidate) {
			return candidate, true
		}
	}

	system32 := filepath.Join(os.Getenv("SystemRoot"), "System32", "Dism.exe")
	if isFile(system32) {
		return system32, true
	}
	if path, err := exec.LookPath("dism.exe"); err == nil {
		return path, true
	}
	return "", false
}

// readKitsRoot reads KitsRoot10 from the given registry view.
func readKitsRoot(view uint32) (string, error) {
	keyPtr, err := syscall.UTF16PtrFromString(kitsRootKey)
	if err != nil {
		return "", err
	}

	var handle syscall.Handle
	ret, _, _ := procRegOpenKeyExW.Call(
		uintptr(hkeyLocalMachine),
		uintptr(unsafe.Pointer(keyPtr)),
		0,
		uintptr(keyRead|view),
		uintptr(unsafe.Pointer(&handle)),
	)
	if ret != 0 {
		return "", errors.New("registry key for the Windows Kits not present")
	}
	defer procRegCloseKey.Call(uintptr(handle))

	valuePtr, err := syscall.UTF16PtrFromString("KitsRoot10")
	if err != nil {
		return "", err
	}

	var valueType, size uint32
	ret, _, _ = procRegQueryValueExW.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(valuePtr)),
		0,
		uintptr(unsafe.Pointer(&valueType)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	if ret != 0 || size == 0 {
		return "", errors.New("KitsRoot10 value not present")
	}
	if valueType != regSZ {
		return "", errors.New("KitsRoot10 is not a string")
	}

	buf := make([]uint16, size/2+1)
	ret, _, _ = procRegQueryValueExW.Call(
		uintptr(handle),
		uintptr(unsafe.Pointer(valuePtr)),
		0,
		uintptr(unsafe.Pointer(&valueType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
	)
	if ret != 0 {
		return "", errors.New("could not read KitsRoot10")
	}

	root := syscall.UTF16ToString(buf)
	runtime.KeepAlive(buf)
	return root, nil
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func programFiles() string {
	if p := os.Getenv("ProgramW6432"); p != "" {
		return p
	}
	return os.Getenv("ProgramFiles")
}

func programFilesX86() string {
	if p := os.Getenv("ProgramFiles(x86)"); p != "" {
		return p
	}
	return os.Getenv("ProgramFiles")
}
