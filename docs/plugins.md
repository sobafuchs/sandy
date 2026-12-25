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

### Minimal example

```sh
#!/bin/sh
set -eu
case "$1" in
base)
  printf '%s\n' '{"env":{"HELLO":"1"},"script":"\necho hello","tools":["hello"]}'
  ;;
provision)
  cat >/dev/null
  printf '%s\n' '{"script":"\necho provisioned"}'
  ;;
launch)
  cat >/dev/null
  printf '%s\n' '{"env":{"HELLO":"launch"}}'
  ;;
*)
  echo "unknown lifecycle: $1" >&2
  exit 64
  ;;
esac
```

## Unsupported in this MVP

The external protocol is deliberately small and declarative:

- External plugins cannot call the Go host `Allocator`, so they cannot dynamically claim ports or create/cleanup plugin bridge directories through sandy.
- `LaunchContribution.Watch` is a Go callback and is not exposed to external plugins; an external plugin cannot register host URL watchers. Any `watch` field is rejected by strict JSON decoding.
- `ports` in external launch contributions are fixed `hostPort`/`guestPort` bindings rather than allocator-managed claims.
- Plugin code runs on the host as the user's process; it is not sandboxed. External plugins that need dynamic host resources or host hooks should be implemented as built-in plugins.

## Security and trust boundary

External plugins are trusted host code. They are executed directly with the user's privileges from the path in user config; sandy does not pass plugin data through a shell. Only enable plugins you trust and control. Project repositories cannot configure external plugins, so cloning or opening a project cannot cause sandy to execute an external plugin.
