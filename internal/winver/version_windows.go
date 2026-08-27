//go:build windows

// Package winver reads version information straight from a Windows binary's
// resource block.
//
// This is the only trustworthy way to answer "which DISM is this?". Parsing
// `dism /?` output is fragile and localized, and the registry records where a
// component was installed, not which build currently sits on disk.
package winver

import (
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"
)

var (
	version                    = syscall.NewLazyDLL("version.dll")
	procGetFileVersionInfoSize = version.NewProc("GetFileVersionInfoSizeW")
	procGetFileVersionInfo     = version.NewProc("GetFileVersionInfoW")
	procVerQueryValue          = version.NewProc("VerQueryValueW")
)

// fixedFileInfo mirrors VS_FIXEDFILEINFO. Only the version fields are used.
type fixedFileInfo struct {
	Signature        uint32
	StrucVersion     uint32
	FileVersionMS    uint32
	FileVersionLS    uint32
	ProductVersionMS uint32
	ProductVersionLS uint32
	FileFlagsMask    uint32
	FileFlags        uint32
	FileOS           uint32
	FileType         uint32
	FileSubtype      uint32
	FileDateMS       uint32
	FileDateLS       uint32
}

const fixedFileInfoSignature = 0xFEEF04BD

// Version is a four-part Windows file version, such as 10.0.19041.1.
type Version struct {
	Major, Minor, Build, Revision uint16
}

func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d.%d", v.Major, v.Minor, v.Build, v.Revision)
}

// AtLeastBuild reports whether this version's build number reaches want.
// Servicing compatibility is decided by build, not by the full version.
func (v Version) AtLeastBuild(want uint16) bool {
	return v.Build >= want
}

// FileVersion reads the version resource of the executable or DLL at path.
func FileVersion(path string) (Version, error) {
	var v Version

	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return v, fmt.Errorf("convert path: %w", err)
	}

	size, _, callErr := procGetFileVersionInfoSize.Call(uintptr(unsafe.Pointer(pathPtr)), 0)
	if size == 0 {
		// A missing file and a file without a version resource both land here,
		// and reporting the first as the second reads as "this binary is odd"
		// when the real answer is "this binary is not there". Callers check for
		// absence with errors.Is, so the distinction has to survive wrapping.
		if _, statErr := os.Stat(path); statErr != nil {
			return v, statErr
		}
		return v, fmt.Errorf("no version resource in %s: %w", path, callErr)
	}

	buf := make([]byte, size)
	ret, _, callErr := procGetFileVersionInfo.Call(
		uintptr(unsafe.Pointer(pathPtr)), 0, size, uintptr(unsafe.Pointer(&buf[0])))
	if ret == 0 {
		return v, fmt.Errorf("read version resource of %s: %w", path, callErr)
	}

	sub, err := syscall.UTF16PtrFromString(`\`)
	if err != nil {
		return v, err
	}

	var info *fixedFileInfo
	var infoLen uint32
	ret, _, callErr = procVerQueryValue.Call(
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(sub)),
		uintptr(unsafe.Pointer(&info)),
		uintptr(unsafe.Pointer(&infoLen)),
	)
	if ret == 0 || info == nil {
		return v, fmt.Errorf("query version of %s: %w", path, callErr)
	}
	if info.Signature != fixedFileInfoSignature {
		return v, fmt.Errorf("version resource of %s is malformed", path)
	}

	v.Major = uint16(info.FileVersionMS >> 16)
	v.Minor = uint16(info.FileVersionMS & 0xFFFF)
	v.Build = uint16(info.FileVersionLS >> 16)
	v.Revision = uint16(info.FileVersionLS & 0xFFFF)

	// info points into buf; keep it alive until every field has been read.
	runtime.KeepAlive(buf)
	return v, nil
}
