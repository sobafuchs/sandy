# Plugins

sandy supports two kinds of plugins:

- **Built-in plugins** compiled into the binary (currently `plannotator`).
- **External plugins** are user-supplied executables discovered from per-plugin user config.

Plugins are disabled by default. Only user config (`$XDG_CONFIG_HOME/sandy/config.toml` or `~/.config/sandy/config.toml`) and built-in defaults control plugin enablement. Project `.sandy/config.toml` files can only add `[network] allow` entries and can never enable or configure plugins.

## Configuration

Built-in plugins need no path:

```toml
[plugins.plannotator]
enabled = true
```

External plugins declare an executable path:

```toml
[plugins.myplugin]
enabled = true
path = "~/bin/sandy-myplugin"
```

- An omitted section or `enabled = false` keeps the plugin disabled and prevents it from being invoked.
- `path` is resolved with `~` / `$HOME` expansion and must name an executable file.
- A section for an unknown plugin name without `path` is an error.
- A built-in plugin name with a `path` is rejected.
- Missing, directory, or non-executable paths produce a clear error when the plugin is enabled.

## JSON lifecycle protocol

When an external plugin is invoked, sandy runs the executable with one lifecycle argument: `base`, `provision`, or `launch`. It writes one JSON context object to stdin and expects one JSON contribution object on stdout.

### Choosing a lifecycle

The three calls correspond to three different times in sandy's lifecycle, with different scope and persistence:

| Lifecycle | When it runs | Scope | What it can return | Use it for |
| --- | --- | --- | --- | --- |
| `base` | While building the shared `agent-base` snapshot | One shared image used by every agent and project | `env`, `script`, `files`, `tools` | Installing a tool/binary or baking shared assets into the base image. |
| `provision` | In a short-lived VM before launching an agent | Per agent; writes to that agent's persistent named volumes | `env`, `mounts`, `script`, `files` | Installing/registering agent-specific plugins or config that should persist across launches. |
| `launch` | While preparing each sandbox launch | One launched sandbox/session | `env`, `mounts`, `ports`, `files` | Per-session env vars, extra mounts, launch-time files, and fixed port bindings. |

- **`base`** files are written before the `base` script runs, and `tools` are verified with `command -v` afterward. `env` is available to the base script. Changes to any `base` contribution invalidate the base fingerprint and trigger a snapshot rebuild.
- **`provision`** runs with the agent's persistent config/data volumes mounted. Its `env`, `mounts`, and `files` are available to the `provision` script; anything the script writes into a persistent volume survives future launches. Provisioning runs before launch and takes the selected `agent` as input. The project directory is deliberately not mounted in the provisioning VM.
- **`provision` must be idempotent setup.** sandy fingerprints everything that determines what provisioning writes — the agent, the provision script, files (including contents), env, mounts, and the `agent-base` fingerprint — and stores it host-side (`provision-<agent>.sha256` in the cache dir) after a successful provision. When the fingerprint is unchanged, the provisioning VM is skipped entirely on later launches; when any input changes (including a base rebuild), provisioning runs again. Do not put per-launch or per-session work in `provision`: it may not run at all. Per-launch contributions belong in `launch`.
- **`launch`** outputs are applied to the actual sandbox that runs the agent: `env` and `mounts` are added to the launch spec, and `files` are copied into the guest before the agent starts. `launch` has no `script` field; put setup commands in `base` or `provision`, or ship a file that the agent/session uses. External `launch` also cannot register host watch hooks.

### Context on stdin

```json
// base
{"plugin":"myplugin","assetsDir":"/home/me/.cache/sandy/assets"}

// provision
{"plugin":"myplugin","agent":"claude","assetsDir":"/home/me/.cache/sandy/assets"}

// launch
{"plugin":"myplugin","agent":"opencode","projectDir":"/path/to/project","cacheDir":"/home/me/.cache/sandy"}
```

Only the fields relevant to the lifecycle are included. `agent` is `claude` or `opencode`.

### Contributions on stdout

`base` returns a `BaseContribution`:

```json
{
  "env": {"MY_PLUGIN_HOME": "/root/.myplugin"},
  "script": "\nmkdir -p /root/.myplugin",
  "files": [{"path": "/etc/myplugin.conf", "data": "aGVsbG8K"}],
  "tools": ["myplugin"]
}
```

`provision` returns a `ProvisionContribution`:

```json
{
  "env": {"MY_PLUGIN_HOME": "/root/.myplugin"},
  "mounts": {"/root/.myplugin": {"kind": "named", "source": "myplugin-data"}},
  "script": "\necho provisioned",
  "files": [{"path": "/etc/myplugin-provision.conf", "data": "cHJvdg=="}]
}
```

`launch` returns a `LaunchContribution`:

```json
{
  "env": {"MY_PLUGIN_SESSION": "1"},
  "mounts": {"/run/myplugin": {"kind": "bind", "source": "/tmp/myplugin"}},
  "ports": [{"hostPort": 19500, "guestPort": 19500}],
  "files": [{"path": "/etc/myplugin-launch.conf", "data": "bGF1bmNo"}]
}
```

Notes:

- `files[].data` is base64, matching Go's `encoding/json` encoding of `[]byte`.
- `mounts[].kind` is `bind` or `named`; `readonly` is optional.
- All fields are optional; omit what the plugin does not contribute.
- Unknown JSON fields are rejected to catch protocol mistakes.
- The process must exit `0`. Stderr diagnostics are forwarded to sandy's stderr. Non-zero exit, malformed JSON, or trailing data produce clear errors.
- Base contributions participate in the `agent-base` fingerprint, including plugin name, env, script, files (paths and bytes), and tools. External `base` output should therefore be deterministic; changing it rebuilds the snapshot.
- Provision contributions participate in the per-agent provision fingerprint (agent, script, files including contents, env, mounts, and the base fingerprint), stored host-side after a successful provision. External `provision` output should therefore be deterministic idempotent setup; changing it re-runs provisioning, and unchanged inputs skip the provisioning VM entirely.

### Minimal example

```sh
#!/bin/sh
set -eu
case "$1" in
base)
  # Runs during agent-base snapshot build: install shared tools/assets here.
  printf '%s\n' '{"env":{"HELLO":"1"},"script":"\necho hello","tools":["hello"]}'
  ;;
provision)
  # Runs per agent before launch: register agent plugins in persistent volumes.
  cat >/dev/null
  printf '%s\n' '{"script":"\necho provisioned"}'
  ;;
launch)
  # Runs for each sandbox launch: add session env/mounts/files/ports.
  cat >/dev/null
  printf '%s\n' '{"env":{"HELLO":"launch"}}'
  ;;
*)
  echo "unknown lifecycle: $1" >&2
  exit 64
  ;;
esac
```

### Practical example: configure an AWS profile

Suppose you want every sandbox to have the AWS CLI and a configured AWS profile, without copying your host `~/.aws` directory into the VM. Configure the plugin in user config:

```toml
[plugins.aws]
enabled = true
path = "~/bin/sandy-aws"
```

Make the executable script `~/bin/sandy-aws`:

```python
#!/usr/bin/env python3
import base64
import json
import os
import sys

action = sys.argv[1]
json.load(sys.stdin)  # consume the context

if action == "base":
    # Install the AWS CLI and create its config directory in the base snapshot.
    print(json.dumps({
        "script": (
            "\nmise use -g --yes awscli@2\n"
            "mise reshim\n"
            "mkdir -p /root/.aws"
        ),
        "tools": ["aws"],
    }))
elif action == "provision":
    # Nothing needed in the per-agent provisioning VM.
    print("{}")
elif action == "launch":
    profile = os.environ.get("SANDY_AWS_PROFILE", "sandbox")
    region = os.environ.get("SANDY_AWS_REGION", "us-east-1")
    config = f"""[profile {profile}]
region = {region}
output = json
"""
    print(json.dumps({
        "env": {"AWS_PROFILE": profile},
        "files": [{
            "path": "/root/.aws/config",
            "data": base64.b64encode(config.encode()).decode(),
        }],
    }))
else:
    sys.exit(f"unknown lifecycle: {action}")
```

Then make it executable:

```sh
chmod +x ~/bin/sandy-aws
```

Now the plugin:

- installs the AWS CLI (`aws`) and creates `/root/.aws` in the shared `agent-base` snapshot during `base`;
- sets `AWS_PROFILE` inside the sandbox during `launch`, defaulting to `$SANDY_AWS_PROFILE` or `sandbox`;
- writes `/root/.aws/config` with a matching `[profile <name>]` section using `$SANDY_AWS_REGION` (default `us-east-1`), `output = json` via base64-encoded `files`;
- returns `{}` from `provision` because nothing needs to be written to the persistent agent volumes.

Because `base` contributes the `aws` tool and install script, changing it invalidates the base fingerprint and rebuilds the snapshot; the CLI is then available in both Claude and OpenCode sandboxes. Running `SANDY_AWS_PROFILE=dev SANDY_AWS_REGION=us-west-2 sandy claude .` gives that sandbox the `dev` profile and region.

Extend the generated config with whatever profile fields you need (`role_arn`, `source_profile`, SSO settings, `credential_process`, etc.). If you need credentials or a credentials file, add another entry to `files` as well; use scoped credentials/SSO where possible since anything written into the sandbox is visible to the agent.

## Unsupported in this MVP

The external protocol is deliberately small and declarative:

- External plugins cannot call the Go host `Allocator`, so they cannot dynamically claim ports or create/cleanup plugin bridge directories through sandy.
- `LaunchContribution.Watch` is a Go callback and is not exposed to external plugins; an external plugin cannot register host URL watchers. Any `watch` field is rejected by strict JSON decoding.
- `ports` in external launch contributions are fixed `hostPort`/`guestPort` bindings rather than allocator-managed claims.
- Plugin code runs on the host as the user's process; it is not sandboxed. External plugins that need dynamic host resources or host hooks should be implemented as built-in plugins.

## Security and trust boundary

External plugins are trusted host code. They are executed directly with the user's privileges from the path in user config; sandy does not pass plugin data through a shell. Only enable plugins you trust and control. Project repositories cannot configure external plugins, so cloning or opening a project cannot cause sandy to execute an external plugin.
