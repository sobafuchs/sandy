package sandy

import (
	"embed"
	"path/filepath"
)

//go:embed assets
var assetsFS embed.FS

// CacheDir is $XDG_CACHE_HOME/sandy, or ~/.cache/sandy.
func CacheDir(host Host) (string, error) {
	if xdg := host.Getenv("XDG_CACHE_HOME"); xdg != "" {
		return filepath.Join(xdg, "sandy"), nil
	}
	home, err := host.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".cache", "sandy"), nil
}

// RuntimeDir is the isolated sandbox runtime state folder under sandy's cache.
func RuntimeDir(host Host) (string, error) {
	cacheDir, err := CacheDir(host)
	if err != nil {
		return "", err
	}
	return filepath.Join(cacheDir, "runtime"), nil
}

// AssetsDir writes the embedded VM config to a cache folder and returns its path.
// Plugins own any additional VM-side files they contribute.
func AssetsDir(host Host) (string, error) {
	cacheDir, err := CacheDir(host)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(cacheDir, "assets")
	if err := host.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}

	entries, err := assetsFS.ReadDir("assets")
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := assetsFS.ReadFile("assets/" + entry.Name())
		if err != nil {
			return "", err
		}
		if err := host.WriteFile(filepath.Join(dir, entry.Name()), data, 0o644); err != nil {
			return "", err
		}
	}
	return dir, nil
}

// ConfigDir is the sandy configuration folder, ~/.config/sandy by default.
func ConfigDir(host Host) (string, error) {
	if xdg := host.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		return filepath.Join(xdg, "sandy"), nil
	}
	home, err := host.HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "sandy"), nil
}
