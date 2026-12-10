//go:build darwin

package clipboard

import (
	"os/exec"
	"strings"
)

// readMacPasteboardStringNative reads the macOS general pasteboard's string
// via the pbpaste command, which outputs the plain-text flavor.
func readMacPasteboardStringNative() (string, bool) {
	out, err := exec.Command("pbpaste", "-Prefer", "txt").Output()
	if err != nil {
		return "", false
	}
	s := strings.TrimRight(string(out), "\n")
	if s == "" {
		return "", false
	}
	return s, true
}
