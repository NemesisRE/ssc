package main

import "testing"

// Only a release sets the version. Whoever builds ssc without it, such as with
// "go install", gets what Go knows about the module.
func TestCurrentVersion(t *testing.T) {
	if got := currentVersion(); got != "(devel)" {
		t.Errorf("built from a checkout: %q", got)
	}
	t.Cleanup(func() { version = "" })
	version = "v1.2.3"
	if got := currentVersion(); got != "v1.2.3" {
		t.Errorf("a release: %q", got)
	}
}
