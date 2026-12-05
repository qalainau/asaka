package asaka

// SetUIBundleHashForTest makes the panels' Inertia version believe that the
// bundle has another hash, as after a go get. It returns the function that
// puts the real one back.
func SetUIBundleHashForTest(hash string) func() {
	old := uiBundleHash
	uiBundleHash = func() string { return hash }
	return func() { uiBundleHash = old }
}
