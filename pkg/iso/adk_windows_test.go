//go:build windows

package iso

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dau-in/kintsugi/internal/winver"
)

// TestDetectFindsDISM must pass on any Windows machine: dism.exe ships with the
// OS. If this fails, detection is broken rather than the environment being
// unusual.
func TestDetectFindsDISM(t *testing.T) {
	tc, err := Detect()
	if err != nil {
		t.Fatalf("detection must not fail on Windows: %v", err)
	}

	if tc.DISMPath == "" {
		t.Fatal("dism.exe ships with Windows and must always be found")
	}
	if _, err := os.Stat(tc.DISMPath); err != nil {
		t.Errorf("reported path does not exist: %v", err)
	}
	if tc.DISMVersion.Major == 0 {
		t.Errorf("version was not read: got %s", tc.DISMVersion)
	}

	t.Logf("toolchain:\n%s", tc.Summary())
}

// TestOscdimgAbsenceIsActionable covers the common case of a machine without
// the ADK. The result must be a clear, fixable error rather than a nil path
// that blows up later in the pipeline.
func TestOscdimgAbsenceIsActionable(t *testing.T) {
	path, err := RequireOscdimg()
	if err == nil {
		if _, statErr := os.Stat(path); statErr != nil {
			t.Errorf("reported oscdimg at %s but it does not exist", path)
		}
		t.Logf("ADK present, oscdimg at %s", path)
		return
	}

	if !errors.Is(err, ErrOscdimgNotFound) {
		t.Fatalf("a missing ADK must report ErrOscdimgNotFound, got: %v", err)
	}
	t.Logf("ADK absent, error is actionable: %v", err)
}

// TestCanService covers the check that would otherwise surface as an opaque
// DISM failure deep inside a build. The second argument is the edition's
// MinDISMBuild from the catalog, which is the servicing family base rather
// than the image's own build number.
func TestCanService(t *testing.T) {
	cases := []struct {
		name         string
		host         winver.Version
		minDISMBuild uint16
		want         bool
	}{
		// LTSC 2021 is build 19044 but its family base is 19041, so a stock
		// Windows 10 host services it without the ADK.
		{"19041 host services LTSC 2021 (base 19041)", winver.Version{Build: 19041}, 19041, true},
		{"19041 host services LTSB 2016 (base 14393)", winver.Version{Build: 19041}, 14393, true},
		// LTSC 2024 is a different family and genuinely needs a newer DISM.
		{"19041 host cannot service LTSC 2024 (base 26100)", winver.Version{Build: 19041}, 26100, false},
		{"26100 host services LTSC 2024", winver.Version{Build: 26100}, 26100, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Toolchain{DISMVersion: tc.host}.CanService(tc.minDISMBuild)
			if got != tc.want {
				t.Errorf("CanService(%d) with host build %d = %v, want %v",
					tc.minDISMBuild, tc.host.Build, got, tc.want)
			}
		})
	}
}

// TestFileVersionReadsSystemBinary checks the version resource reader against a
// binary whose version is knowable independently.
//
// Only the build number is asserted, and deliberately so: Dism.exe reports
// major.minor 6.2 in its VS_FIXEDFILEINFO resource even on Windows 10, where
// the string resource says 10.0. Many Windows components carry that legacy
// major/minor, so servicing decisions must be made on the build number alone.
func TestFileVersionReadsSystemBinary(t *testing.T) {
	path := filepath.Join(os.Getenv("SystemRoot"), "System32", "Dism.exe")
	v, err := winver.FileVersion(path)
	if err != nil {
		t.Fatalf("reading the version of %s must work: %v", path, err)
	}
	if v.Build < 10240 {
		t.Errorf("build = %d, implausibly low for a Windows 10 or later binary", v.Build)
	}
	t.Logf("%s is %s (note the legacy major.minor)", filepath.Base(path), v)
}

func TestFileVersionRejectsNonBinary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-a-binary.txt")
	if err := os.WriteFile(path, []byte("plain text"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := winver.FileVersion(path); err == nil {
		t.Error("a file with no version resource must be an error, not a zero version")
	}
}
