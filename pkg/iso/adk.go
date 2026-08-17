// Package iso locates the external tooling needed to rebuild a bootable image
// and, later, drives it.
//
// oscdimg.exe ships only inside the Windows ADK and is not redistributable, so
// Kintsugi finds the user's copy rather than carrying one. When it is missing,
// the failure has to be actionable: the preflight screen tells the user which
// ADK component to install, and nothing starts until it is there.
package iso

import (
	"errors"
	"fmt"

	"github.com/dau-in/kintsugi/internal/winver"
)

// ErrOscdimgNotFound means the ADK's Deployment Tools component is not
// installed, or is installed somewhere this build does not look.
var ErrOscdimgNotFound = errors.New("oscdimg.exe not found: install the Windows ADK \"Deployment Tools\" component")

// ADKDownloadURL is shown to the user when the toolchain is missing. The ADK
// is fetched from Microsoft directly; third-party copies of the loose binary
// are never suggested.
const ADKDownloadURL = "https://learn.microsoft.com/windows-hardware/get-started/adk-install"

// Toolchain describes the external tools found on this system, and is what the
// preflight screen renders.
type Toolchain struct {
	// OscdimgPath is empty when the tool was not found.
	OscdimgPath string
	// OscdimgVersion is the version resource of that binary, when readable.
	OscdimgVersion winver.Version

	// DISMPath is the dism.exe that will service images.
	DISMPath string
	// DISMVersion decides which target builds can be serviced at all.
	DISMVersion winver.Version
}

// CanService reports whether the located DISM is new enough for an edition,
// given that edition's MinDISMBuild from the catalog.
//
// The argument is deliberately *not* the image's build number. Builds 19041
// through 19045 share one servicing family, so DISM 19041 services a 19044
// image perfectly well; comparing against 19044 would reject a working
// toolchain. The catalog therefore records the family base, and this compares
// against that.
//
// The check exists because the alternative is an opaque DISM failure partway
// through a build. The common case is real: a Windows 10 host carries DISM
// 19041, which genuinely cannot service a 26100 image without the ADK.
func (t Toolchain) CanService(minDISMBuild uint16) bool {
	return t.DISMVersion.AtLeastBuild(minDISMBuild)
}

// Summary renders the toolchain for a log or the preflight panel.
func (t Toolchain) Summary() string {
	oscdimg := "not found"
	if t.OscdimgPath != "" {
		oscdimg = fmt.Sprintf("%s (%s)", t.OscdimgPath, t.OscdimgVersion)
	}
	dism := "not found"
	if t.DISMPath != "" {
		dism = fmt.Sprintf("%s (%s)", t.DISMPath, t.DISMVersion)
	}
	return fmt.Sprintf("oscdimg: %s\ndism:    %s", oscdimg, dism)
}
