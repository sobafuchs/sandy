package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sobafuchs/sandy/internal"
)

type engineTestHost struct {
	sandy.Host
	env map[string]string
}

func (h engineTestHost) Getenv(key string) string           { return h.env[key] }
func (h engineTestHost) HomeDir() (string, error)           { return "/home/u", nil }
func (h engineTestHost) MkdirAll(string, os.FileMode) error { return nil }

func TestNewSDKEngineIsolatesEnvironment(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", "/xdg/cache")
	t.Setenv("MSB_HOME", "/user/msb-home")
	t.Setenv("MSB_CONFIG_PATH", "/user/msb-config.json")
	t.Setenv("MSB_BACKEND", "remote")

	engine, err := newSDKEngine(engineTestHost{env: map[string]string{"XDG_CACHE_HOME": "/xdg/cache"}})
	if err != nil {
		t.Fatal(err)
	}

	wantHome := filepath.Join("/xdg/cache", "sandy", "runtime")
	wantConfig := filepath.Join(wantHome, "config.json")
	if engine.home != wantHome || engine.configPath != wantConfig {
		t.Fatalf("paths = %q, %q; want %q, %q", engine.home, engine.configPath, wantHome, wantConfig)
	}
	if got := os.Getenv("MSB_HOME"); got != wantHome {
		t.Fatalf("MSB_HOME = %q, want %q", got, wantHome)
	}
	if got := os.Getenv("MSB_CONFIG_PATH"); got != wantConfig {
		t.Fatalf("MSB_CONFIG_PATH = %q, want %q", got, wantConfig)
	}
	if got := os.Getenv("MSB_BACKEND"); got != "" {
		t.Fatalf("MSB_BACKEND = %q, want unset", got)
	}
}
