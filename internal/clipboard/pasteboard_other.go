//go:build !darwin

package clipboard

func readMacPasteboardStringNative() (string, bool) {
	return "", false
}
