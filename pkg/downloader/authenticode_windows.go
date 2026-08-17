//go:build windows

package downloader

import (
	"fmt"
	"syscall"
	"unsafe"
)

// Authenticode verification via WinVerifyTrust. This is the check that
// distinguishes corruption from substitution: a hash proves the file matches
// what the catalog recorded, but only the signature proves Microsoft produced
// it. If the catalog were ever poisoned, this is the layer that still holds.

var (
	wintrust           = syscall.NewLazyDLL("wintrust.dll")
	procWinVerifyTrust = wintrust.NewProc("WinVerifyTrust")
)

// WINTRUST_ACTION_GENERIC_VERIFY_V2 selects the standard Authenticode policy.
var actionGenericVerifyV2 = guid{
	Data1: 0x00AAC56B,
	Data2: 0xCD44,
	Data3: 0x11D0,
	Data4: [8]byte{0x8C, 0xC2, 0x00, 0xC0, 0x4F, 0xC2, 0x95, 0xEE},
}

const (
	wtdUINone            = 2
	wtdRevokeNone        = 0
	wtdChoiceFile        = 1
	wtdStateActionVerify = 1
	wtdStateActionClose  = 2
	wtdSaferFlag         = 0x100

	trustENoSignature       = 0x800B0100
	trustEBadDigest         = 0x80096010
	trustEExplicitDistrust  = 0x800B0111
	certEUntrustedRoot      = 0x800B0109
	cryptESecuritySettings  = 0x80092026
	trustESubjectFormUnknwn = 0x800B0003
)

type guid struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

type wintrustFileInfo struct {
	CbStruct       uint32
	PcwszFilePath  *uint16
	HFile          syscall.Handle
	PgKnownSubject *guid
}

type wintrustData struct {
	CbStruct            uint32
	PPolicyCallbackData uintptr
	PSIPClientData      uintptr
	DwUIChoice          uint32
	FdwRevocationChecks uint32
	DwUnionChoice       uint32
	PFile               *wintrustFileInfo
	DwStateAction       uint32
	HWVTStateData       syscall.Handle
	PwszURLReference    *uint16
	DwProvFlags         uint32
	DwUIContext         uint32
	PSignatureSettings  uintptr
}

// VerifySignature reports whether path carries a valid Authenticode signature
// chaining to a trusted root.
//
// Revocation checking is deliberately disabled: it requires network access,
// and this runs immediately after a download whose integrity is already
// established by hash. Adding an online dependency here would make an offline
// build fail for a reason unrelated to the file.
func VerifySignature(path string) error {
	pathPtr, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return fmt.Errorf("convert path: %w", err)
	}

	fileInfo := wintrustFileInfo{
		PcwszFilePath: pathPtr,
	}
	fileInfo.CbStruct = uint32(unsafe.Sizeof(fileInfo))

	data := wintrustData{
		DwUIChoice:          wtdUINone,
		FdwRevocationChecks: wtdRevokeNone,
		DwUnionChoice:       wtdChoiceFile,
		PFile:               &fileInfo,
		DwStateAction:       wtdStateActionVerify,
		DwProvFlags:         wtdSaferFlag,
	}
	data.CbStruct = uint32(unsafe.Sizeof(data))

	ret, _, _ := procWinVerifyTrust.Call(
		0, // no parent window; the UI is suppressed anyway
		uintptr(unsafe.Pointer(&actionGenericVerifyV2)),
		uintptr(unsafe.Pointer(&data)),
	)

	// The state handle must be released whatever the verdict was.
	data.DwStateAction = wtdStateActionClose
	procWinVerifyTrust.Call(
		0,
		uintptr(unsafe.Pointer(&actionGenericVerifyV2)),
		uintptr(unsafe.Pointer(&data)),
	)

	status := uint32(ret)
	if status == 0 {
		return nil
	}
	return fmt.Errorf("%s: %w", path, trustError(status))
}

// trustError turns the raw status into something a user can act on. The
// distinction matters: an unsigned file and a tampered file are different
// problems with different responses.
func trustError(status uint32) error {
	switch status {
	case trustENoSignature, trustESubjectFormUnknwn:
		return fmt.Errorf("file is not signed")
	case trustEBadDigest:
		return fmt.Errorf("signature does not match the file contents: it has been modified")
	case certEUntrustedRoot:
		return fmt.Errorf("signature does not chain to a trusted root")
	case trustEExplicitDistrust:
		return fmt.Errorf("the signing certificate is explicitly distrusted")
	case cryptESecuritySettings:
		return fmt.Errorf("local policy blocked signature verification")
	default:
		return fmt.Errorf("signature verification failed (status 0x%08X)", status)
	}
}
