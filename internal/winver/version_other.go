//go:build !windows

package winver

import (
	"errors"
	"fmt"
)

// ErrUnsupported is returned on platforms with no Windows version resources.
var ErrUnsupported = errors.New("reading Windows file versions requires Windows")

// Version is a four-part Windows file version, such as 10.0.19041.1.
type Version struct {
	Major, Minor, Build, Revision uint16
}

func (v Version) String() string {
	return fmt.Sprintf("%d.%d.%d.%d", v.Major, v.Minor, v.Build, v.Revision)
}

// AtLeastBuild reports whether this version's build number reaches want.
func (v Version) AtLeastBuild(want uint16) bool {
	return v.Build >= want
}

// FileVersion always fails on non-Windows platforms.
func FileVersion(path string) (Version, error) {
	return Version{}, ErrUnsupported
}
