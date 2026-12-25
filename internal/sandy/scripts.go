package sandy

// Shell snippets ported from the bash scripts. They run inside the VM, so they
// keep the original $ variables verbatim.

const agentBaseBootstrap = `export PATH="/root/.local/bin:/root/.npm-global/bin:/root/go/bin:/mise/shims:$PATH"
export DEBIAN_FRONTEND=noninteractive
export DEBCONF_NONINTERACTIVE_SEEN=true

mise use -g --yes "node@$SANDY_NODE_VERSION" "python@$SANDY_PYTHON_VERSION" "go@$SANDY_GO_VERSION"
# psql + server binaries; nothing is started
mise use -g --yes "github:theseus-rs/postgresql-binaries@$SANDY_POSTGRESQL_VERSION"
mise reshim

for agent in $SANDY_AGENTS; do
  case "$agent" in
    claude)
      npm install -g --allow-scripts=@anthropic-ai/claude-code "@anthropic-ai/claude-code@$SANDY_CLAUDE_VERSION"
      ;;
    opencode)
      npm install -g --allow-scripts=@opencode/cli "@opencode/cli@$SANDY_OPENCODE_VERSION"
      ;;
  esac
done

apt-get update </dev/null && \
  apt-get install -y --no-install-recommends \
    curl git ca-certificates openssh-client socat </dev/null

mkdir -p /root/.ssh && chmod 700 /root/.ssh

if ! grep -qs '^github.com ' /root/.ssh/known_hosts; then
  cat >> /root/.ssh/known_hosts <<'EOF'
github.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl
github.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBEmKSENjQEezOmxkZMy7opKgwFB9nkt5YRrYMjNuG5N87uRgg6CLrbo5wAdT/y6v0mKV0U2w0WZ2YB/++Tpockg=
github.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABgQCj7ndNxQowgcQnjshcLrqPEiiphnt+VTTvDP6mHBL9j1aNUkY4Ue1gvwnGLVlOhGeYrnZaMgRK6+PKCUXaDbC7qtbW8gIkhL7aGCsOr/C56SJMy/BCZfxd1nWzAOxSDPgVsmerOBYfNqltV9/hWCqBywINIR+5dIg6JTJ72pcEpEjcYgXkE2YEFXV1JHnsKgbLWNlhScqb2UmyRkQyytRLtL+38TGxkxCflmO+5Z8CSSNY7GidjMIZ7Q4zMjA2n1nGrlTDkzwDCsw+wqFPGQA179cnfGWOWRVruj16z6XyvxvjJwbz0wQZ75XK5tKSb7FNyeIEs4TT4jk+S4dhPeAUC5y+bDYirYgM4GC7uEnztnZyaVWQ7B381AK4Qdrwt51ZqExKbQpTUNn+EjqoTwvqNj4kqx5QUCI0ThS/YkOxJCXmPUWZbhjpCg56i+2aB6CmK2JGhn57K5mj0MNdBXA4/WnwH6XoPWJzK5Nyu2zB3nAZp+S5hpQs+p1vN1/wsjk=
EOF
  chmod 644 /root/.ssh/known_hosts
fi

if ! grep -qs '^gitlab.com ' /root/.ssh/known_hosts; then
  cat >> /root/.ssh/known_hosts <<'EOF'
gitlab.com ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIAfuCHKVTjquxvt6CM6tdG4SLp1Btn/nOeHHE5UOzRdf
gitlab.com ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABBBFSMqzJeV9rUzU4kWitGjeR4PWSa29SPqJ1fVkhtj3Hw9xjLVXVYrU9QlYWrOLXBpQ6KWjbjTDTdDkoohFzgbEY=
gitlab.com ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQCsj2bNKTBSpIYDEGk9KxsGh3mySTRgMtXL583qmBpzeQ+jqCMRgBqB98u3z++J1sKlXHWfM9dyhSevkMwSbhoR8XIq/U0tCNyokEi/ueaBMCvbcTHhO7FcwzY92WK4Yt0aGROY5qX2UKSeOvuP4D6TPqKF1onrSzH9bx9XUf2lEdWT/ia1NEKjunUqu1xOB/StKDHMoX4/OKyIzuS0q/T1zOATthvasJFoPrAjkohTyaDUz2LN5JoH839hViyEG82yB+MjcFV5MU3N1l1QL3cVUCh93xSaua1N85qivl+siMkPGbO5xR/En4iEY6K2XPASUEMaieWVNTRCtJ4S8H+9
EOF
  chmod 644 /root/.ssh/known_hosts
fi

if [ ! -x /root/.local/bin/plannotator ]; then
  curl -fsSL https://plannotator.ai/install.sh | bash -s -- --non-interactive --no-extras
fi

cp /etc/plannotator-presenter.sh /root/.local/bin/plannotator-presenter
chmod 0755 /root/.local/bin/plannotator-presenter`

const claudeProvision = `export PATH="/root/.local/bin:/root/.npm-global/bin:/root/go/bin:/mise/shims:$PATH"

for tool in node go python3 psql claude plannotator; do
  command -v "$tool" >/dev/null || { echo "error: $tool is missing from agent-base" >&2; exit 1; }
done

if ! grep -qs "plannotator@plannotator" /root/.claude/plugins/installed_plugins.json; then
  claude plugin install plannotator --marketplace backnotprop/plannotator --yes
fi

python3 - <<'PY'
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

const opencodeProvision = `export PATH="/root/.local/bin:/root/.npm-global/bin:/root/go/bin:/mise/shims:$PATH"

for tool in node go python3 opencode plannotator; do
  command -v "$tool" >/dev/null || { echo "error: $tool is missing from agent-base" >&2; exit 1; }
done

opencode service set hostname 0.0.0.0
opencode service set port 49375

if ! grep -qs "@plannotator/opencode" \
    /root/.config/opencode/opencode.json \
    /root/.config/opencode/opencode.jsonc; then
  opencode plugin add @plannotator/opencode@latest
fi

python3 - <<'PY'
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

const claudeGuestCommand = `export PATH="/root/.local/bin:/root/.npm-global/bin:/root/go/bin:/mise/shims:$PATH"
if [ "${SANDY_DENY_SECRETS:-}" = "1" ]; then
  for f in .env app.env; do
    if [ ! -e /run/plannotator-browser/$f ] || cat /run/plannotator-browser/$f >/dev/null 2>&1; then
      echo "error: $f files are not blocked from this VM, refusing to start" >&2
      exit 1
    fi
  done
fi
# Connect to the SSH agent forwarded from the host when configured.
if [ "${SANDY_SSH_AUTH:-}" = "1" ]; then
  socat UNIX-LISTEN:/tmp/ssh-agent.sock,fork,unlink-early,mode=600 VSOCK-CONNECT:2:3552 &
  export SSH_AUTH_SOCK=/tmp/ssh-agent.sock
fi
# Pass the project's mise [env] to claude. Keep PATH on shims so other mounted repos use their own tool versions.
if mise exec -- true; then
  exec mise exec -- env PATH="$PATH" claude --dangerously-skip-permissions
fi
exec claude --dangerously-skip-permissions`

const opencodeGuestCommand = `export PATH="/root/.local/bin:/root/.npm-global/bin:/root/go/bin:/mise/shims:$PATH"
if [ "${SANDY_DENY_SECRETS:-}" = "1" ]; then
  for f in .env app.env; do
    if [ ! -e /run/plannotator-browser/$f ] || cat /run/plannotator-browser/$f >/dev/null 2>&1; then
      echo "error: $f files are not blocked from this VM, refusing to start" >&2
      exit 1
    fi
  done
fi
if opencode --standalone auth list 2>/dev/null | grep -q "No authenticated integrations"; then
  if grep -qs '"integrationID"' /etc/opencode-auth.json; then
    opencode --standalone auth import < /etc/opencode-auth.json || true
  fi
fi
# Connect to the SSH agent forwarded from the host when configured.
if [ "${SANDY_SSH_AUTH:-}" = "1" ]; then
  socat UNIX-LISTEN:/tmp/ssh-agent.sock,fork,unlink-early,mode=600 VSOCK-CONNECT:2:3552 &
  export SSH_AUTH_SOCK=/tmp/ssh-agent.sock
fi
exec opencode`

func provisionScript(agent Agent) string {
	if agent == AgentClaude {
		return claudeProvision
	}
	return opencodeProvision
}

func guestCommand(agent Agent) string {
	if agent == AgentClaude {
		return claudeGuestCommand
	}
	return opencodeGuestCommand
}
