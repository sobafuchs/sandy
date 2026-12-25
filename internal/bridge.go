package sandy

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	plannotatorPortStart = 19432
	plannotatorPortMax   = 19531
	opencodeHostStart    = 49375
)

// Claim is a reserved Plannotator port and its browser bridge folder.
type Claim struct {
	Port         int
	OpencodePort int
	BridgeRoot   string
	BridgeDir    string
	PIDFile      string
}

// ClaimPort picks the first free port in 19432..19531 and creates its bridge folder.
func ClaimPort(host Host, bridgeRoot string, opencodeGuestPort int) (*Claim, error) {
	if err := host.MkdirAll(bridgeRoot, 0o755); err != nil {
		return nil, err
	}

	pid := os.Getpid()
	tmp := filepath.Join(bridgeRoot, fmt.Sprintf(".claim.%d", pid))
	if err := host.WriteFile(tmp, []byte(strconv.Itoa(pid)+"\n"), 0o644); err != nil {
		return nil, err
	}
	defer func() { _ = host.RemoveAll(tmp) }()

	for port := plannotatorPortStart; port <= plannotatorPortMax; port++ {
		claimFile := filepath.Join(bridgeRoot, fmt.Sprintf("%d.pid", port))
		if data, err := host.ReadFile(claimFile); err == nil {
			if oldPID, convErr := strconv.Atoi(strings.TrimSpace(string(data))); convErr == nil && !host.ProcessAlive(oldPID) {
				_ = host.RemoveAll(claimFile)
			}
		}
		if err := host.Link(tmp, claimFile); err != nil {
			continue
		}
		host.Sleep(300 * time.Millisecond)
		data, err := host.ReadFile(claimFile)
		if err != nil || strings.TrimSpace(string(data)) != strconv.Itoa(pid) {
			continue
		}
		opencodePort := opencodeHostStart + port - plannotatorPortStart
		if !host.PortInUse(port) && (opencodeGuestPort == 0 || !host.PortInUse(opencodePort)) {
			bridgeDir := filepath.Join(bridgeRoot, strconv.Itoa(port))
			_ = host.RemoveAll(bridgeDir)
			if err := host.MkdirAll(bridgeDir, 0o755); err != nil {
				return nil, err
			}
			// Canaries: the VM refuses to start if it can read these.
			if err := host.WriteFile(filepath.Join(bridgeDir, ".env"), []byte("canary\n"), 0o644); err != nil {
				return nil, err
			}
			if err := host.WriteFile(filepath.Join(bridgeDir, "app.env"), []byte("canary\n"), 0o644); err != nil {
				return nil, err
			}
			return &Claim{
				Port:         port,
				OpencodePort: opencodePort,
				BridgeRoot:   bridgeRoot,
				BridgeDir:    bridgeDir,
				PIDFile:      claimFile,
			}, nil
		}
		_ = host.RemoveAll(claimFile)
	}
	return nil, errors.New("no free port between 19432 and 19531")
}

// Cleanup removes the bridge folder and releases the port claim.
func (c *Claim) Cleanup(host Host) {
	_ = host.RemoveAll(c.BridgeDir)
	_ = host.RemoveAll(c.PIDFile)
}

// WatchBridge opens presenter URLs as they appear in the bridge folder.
func WatchBridge(ctx context.Context, host Host, bridgeDir string) {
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
						host.OpenURL(url)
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
