package sandy

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

//go:embed assets/plugins/plannotator/presenter.sh
var plannotatorPresenter []byte

const (
	plannotatorName       = "plannotator"
	plannotatorTitle      = "Plannotator"
	plannotatorPortStart  = 19432
	plannotatorPortMax    = 19531
	plannotatorBridgeRoot = "plannotator-browser"
)

// plannotatorPlugin provides the Plannotator CLI, agent plugin, browser bridge
// and presenter inside sandy.
type plannotatorPlugin struct{}

func (plannotatorPlugin) Name() string  { return plannotatorName }
func (plannotatorPlugin) Title() string { return plannotatorTitle }

func (plannotatorPlugin) Base(string) (BaseContribution, error) {
	return BaseContribution{
		Script: plannotatorBaseScript,
		Files:  []GuestFile{plannotatorPresenterFile()},
		Tools:  []string{"plannotator"},
	}, nil
}

func (plannotatorPlugin) Provision(agent Agent, _ string) (ProvisionContribution, error) {
	script := plannotatorOpencodeProvision
	if agent == AgentClaude {
		script = plannotatorClaudeProvision
	}
	return ProvisionContribution{
		Env: map[string]string{
			"PLANNOTATOR_DATA_DIR": "/root/.local/share/plannotator",
			"PLANNOTATOR_REMOTE":   "1",
			"PLANNOTATOR_URL_HOST": "localhost",
		},
		Mounts: map[string]MountSpec{
			"/root/.local/share/plannotator": {Kind: MountNamed, Source: "plannotator-data"},
		},
		Script: script,
		Files:  []GuestFile{plannotatorPresenterFile()},
	}, nil
}

func (plannotatorPlugin) Launch(ctx LaunchContext) (LaunchContribution, error) {
	bridgeRoot := filepath.Join(ctx.CacheDir, plannotatorBridgeRoot)
	opencodeGuestPort := 0
	if ctx.Agent == AgentOpencode {
		opencodeGuestPort = OpencodeGuestPort
	}
	claim, err := claimPlannotatorPort(ctx.Host, bridgeRoot, opencodeGuestPort)
	if err != nil {
		return LaunchContribution{}, err
	}
	slot := claim.Port - plannotatorPortStart + 1
	return LaunchContribution{
		Env: map[string]string{
			"PLANNOTATOR_DATA_DIR": "/root/.local/share/plannotator",
			"PLANNOTATOR_REMOTE":   "1",
			"PLANNOTATOR_URL_HOST": "localhost",
			"PLANNOTATOR_PORT":     strconv.Itoa(claim.Port),
		},
		Mounts: map[string]MountSpec{
			"/root/.local/share/plannotator": {Kind: MountNamed, Source: "plannotator-data"},
			"/run/plannotator-browser":       {Kind: MountBind, Source: claim.BridgeDir},
		},
		Ports: []PortSpec{{HostPort: claim.Port, GuestPort: claim.Port}},
		Files: []GuestFile{plannotatorPresenterFile()},
		Slot:  slot,
		Watch: func(ctx context.Context, host Host) {
			watchBridge(ctx, host, plannotatorTitle, claim.BridgeDir)
		},
		Cleanup: func(host Host) {
			claim.Cleanup(host)
		},
	}, nil
}

func plannotatorPresenterFile() GuestFile {
	return GuestFile{
		Path: "/etc/plannotator-presenter.sh",
		Data: plannotatorPresenter,
	}
}

type plannotatorClaim struct {
	Port       int
	BridgeRoot string
	BridgeDir  string
	PIDFile    string
}

// claimPlannotatorPort picks the first free port in 19432..19531 and creates
// its bridge folder.
func claimPlannotatorPort(host Host, bridgeRoot string, opencodeGuestPort int) (*plannotatorClaim, error) {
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
			return &plannotatorClaim{
				Port:       port,
				BridgeRoot: bridgeRoot,
				BridgeDir:  bridgeDir,
				PIDFile:    claimFile,
			}, nil
		}
		_ = host.RemoveAll(claimFile)
	}
	return nil, errors.New("no free port between 19432 and 19531")
}

// Cleanup removes the bridge folder and releases the port claim.
func (c *plannotatorClaim) Cleanup(host Host) {
	_ = host.RemoveAll(c.BridgeDir)
	_ = host.RemoveAll(c.PIDFile)
}

const plannotatorBaseScript = `

if [ ! -x /root/.local/bin/plannotator ]; then
  curl -fsSL https://plannotator.ai/install.sh | bash -s -- --non-interactive --no-extras
fi

cp /etc/plannotator-presenter.sh /root/.local/bin/plannotator-presenter
chmod 0755 /root/.local/bin/plannotator-presenter`

const plannotatorClaudeProvision = `export PATH="/root/.local/bin:/root/.npm-global/bin:/root/go/bin:/mise/shims:$PATH"

for tool in plannotator; do
  command -v "$tool" >/dev/null || { echo "error: $tool is missing from agent-base" >&2; exit 1; }
done

if ! grep -qs "plannotator@plannotator" /root/.claude/plugins/installed_plugins.json; then
  claude plugin install plannotator --marketplace backnotprop/plannotator --yes
fi

` + plannotatorConfigScript

const plannotatorOpencodeProvision = `export PATH="/root/.local/bin:/root/.npm-global/bin:/root/go/bin:/mise/shims:$PATH"

for tool in plannotator; do
  command -v "$tool" >/dev/null || { echo "error: $tool is missing from agent-base" >&2; exit 1; }
done

if ! grep -qs "@plannotator/opencode" \
    /root/.config/opencode/opencode.json \
    /root/.config/opencode/opencode.jsonc; then
  opencode plugin add @plannotator/opencode@latest
fi

` + plannotatorConfigScript

const plannotatorConfigScript = `python3 - <<'PY'
import json
from pathlib import Path

path = Path("/root/.local/share/plannotator/config.json")
try:
    config = json.loads(path.read_text())
except Exception:
    config = {}

if not isinstance(config.get("theme"), dict):
    config["theme"] = {}
config["theme"].update({"mode": "light", "light": "solarized"})
config["theme"].setdefault("dark", "solarized")

config["presenter"] = {
    "command": "/root/.local/bin/plannotator-presenter",
    "when": "always",
}

path.parent.mkdir(parents=True, exist_ok=True)
path.write_text(json.dumps(config, indent=2) + "\n")
PY`
