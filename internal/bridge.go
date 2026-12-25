package sandy

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// watchBridge opens presenter URLs as they appear in the bridge folder.
func watchBridge(ctx context.Context, host Host, label, bridgeDir string) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			default:
			}
			entries, err := host.ReadDir(bridgeDir)
			if err == nil {
				for _, entry := range entries {
					if entry.IsDir() || !strings.HasPrefix(entry.Name(), "url.") {
						continue
					}
					path := filepath.Join(bridgeDir, entry.Name())
					data, readErr := host.ReadFile(path)
					_ = host.RemoveAll(path)
					url := strings.TrimSpace(string(data))
					if readErr == nil && url != "" {
						host.OpenURL(label, url)
					}
				}
			}
			host.Sleep(200 * time.Millisecond)
		}
	}()
}

// ParseMount extracts source and destination from -v SOURCE:DEST[:OPTIONS].
// A bare path without a colon is mounted at the same destination path.
func ParseMount(spec string) (Mount, error) {
	if spec == "" {
		return Mount{}, fmt.Errorf("invalid mount %q, expected SOURCE:DEST[:OPTIONS]", spec)
	}
	if !strings.Contains(spec, ":") {
		return Mount{Source: spec, Dest: spec}, nil
	}
	parts := strings.Split(spec, ":")
	if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
		return Mount{}, fmt.Errorf("invalid mount %q, expected SOURCE:DEST[:OPTIONS]", spec)
	}
	m := Mount{Source: parts[0], Dest: parts[1]}
	for _, opt := range parts[2:] {
		if opt == "ro" {
			m.ReadOnly = true
		}
	}
	return m, nil
}

// ResolveMountSource expands ~/ paths relative to the home directory.
func ResolveMountSource(host Host, source string) (string, error) {
	if strings.HasPrefix(source, "~/") {
		home, err := host.HomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimPrefix(source, "~/")), nil
	}
	return source, nil
}
