package sandy

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type pathHost struct {
	Host
	env   map[string]string
	home  string
	files map[string][]byte
}

func (h pathHost) Getenv(key string) string                    { return h.env[key] }
func (h pathHost) HomeDir() (string, error)                    { return h.home, nil }
func (h pathHost) Output(context.Context, Cmd) (string, error) { return "", os.ErrNotExist }
func (h pathHost) ReadFile(path string) ([]byte, error) {
	if data, ok := h.files[path]; ok {
		return data, nil
	}
	return nil, os.ErrNotExist
}

func (h pathHost) Platform() (string, string) { return "linux", "amd64" }

func (h pathHost) KVM() (bool, bool) { return true, true }

func TestPathsUseSandyNamespace(t *testing.T) {
	host := pathHost{env: map[string]string{}, home: "/home/u"}

	cacheDir, err := CacheDir(host)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/home/u", ".cache", "sandy"); cacheDir != want {
		t.Fatalf("CacheDir = %q, want %q", cacheDir, want)
	}

	runtimeDir, err := RuntimeDir(host)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(cacheDir, "runtime"); runtimeDir != want {
		t.Fatalf("RuntimeDir = %q, want %q", runtimeDir, want)
	}

	configDir, err := ConfigDir(host)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/home/u", ".config", "sandy"); configDir != want {
		t.Fatalf("ConfigDir = %q, want %q", configDir, want)
	}

	host.env["XDG_CACHE_HOME"] = "/xdg/cache"
	cacheDir, err = CacheDir(host)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/xdg/cache", "sandy"); cacheDir != want {
		t.Fatalf("CacheDir with XDG = %q, want %q", cacheDir, want)
	}

	host.env["XDG_CONFIG_HOME"] = "/xdg/config"
	configDir, err = ConfigDir(host)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join("/xdg/config", "sandy"); configDir != want {
		t.Fatalf("ConfigDir with XDG = %q, want %q", configDir, want)
	}
}
