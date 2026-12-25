package main

import "testing"

func TestCurrentVersionExplicit(t *testing.T) {
	original := version
	t.Cleanup(func() { version = original })

	version = "v1.2.3-rc.1"
	if got := currentVersion(); got != "1.2.3-rc.1" {
		t.Fatalf("currentVersion() = %q, want %q", got, "1.2.3-rc.1")
	}
}

func TestCurrentVersionDevFallback(t *testing.T) {
	original := version
	t.Cleanup(func() { version = original })

	version = ""
	if got := currentVersion(); got == "" {
		t.Fatal("currentVersion() returned empty string")
	}
}
