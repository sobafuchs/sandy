# Architecture

![sandy architecture](architecture.svg)

sandy wraps the [microsandbox Go SDK](https://github.com/superradcompany/microsandbox/tree/main/sdk/go) under the hood. The CLI manages snapshots, volumes, network policy, mounts, ports, vsock routes and lifecycle through the SDK, and confines all runtime, cache and config files to sandy's own directories (`$XDG_CACHE_HOME/sandy` or `~/.cache/sandy`) without reading or writing global microsandbox state.

## Layers

1. **CLI host setup.** `sandy` loads `~/.config/sandy/config.toml` (or the built-in defaults), claims the first free Plannotator port, and creates the bridge folder with its PID claim file. Before launch it plans any `[mounts] exclude` matches under each host bind mount using only the user configuration; project `.sandy/config.toml` files can only add network allow entries.
2. **Base image build.** `agent-base` is built once from the configured base image (default `jdxcode/mise:2026.12.16-debian`, set via `[base] image` in `~/.config/sandy/config.toml`) in a temporary `agent-base-build` VM using the CPU/memory from `[resources]` (default 2 CPUs / 4 GiB). It installs the shared toolchain (Node, Python, Go, mise, Plannotator) using version ranges from `[tools]` in `config.toml`, plus the agent CLIs enabled by `[agents] enabled` (both `claude` and `opencode` by default), then records a content fingerprint in `/etc/agent-base-version` and captures a disk snapshot. A host stamp at `$XDG_CACHE_HOME/sandy/agent-base.sha256` (default `~/.cache/sandy/agent-base.sha256`) avoids rebuilding while the fingerprint matches. The snapshot contains no project files, credentials or auth state.
3. **Provisioning VM.** A VM restored from the base snapshot mounts only the shared named volumes. It installs the agent plugin/config into `claude-config`/`opencode-config` and prepares Plannotator config. OpenCode auth remains separate and is exported from the host at launch.
4. **Per-launch sandbox.** Each `sandy opencode .` or `sandy claude .` restores the head of `agent-base` into a fresh VM and layers the launch-specific state on top:
   - the chosen project folder at `/workspace`, extra `-v` mounts, and the Plannotator browser bridge;
   - shared named volumes (`go-path`, `go-cache`, `plannotator-data`, `mise-state` for mise trust/config state, agent config/cache, plus per-VM `opencode-data-<vm>` and `opencode-state-<vm>` for OpenCode);
   - guest files copied in (`/etc/gitconfig` from the file configured in `config.toml`, `/etc/opencode-auth.json` for OpenCode);
   - guest-side overmount masks for paths matching `[mounts] exclude`, applied before the agent attaches. Each matching path that exists at launch is covered with an empty file or directory so the underlying host bind mount stays live for other paths and host files are untouched. This is best-effort: paths created after launch are not masked, names may still appear in listings with empty content, and a root guest process could unmount the masks;
   - published loopback ports, the host SSH agent over vsock (only when `[ssh] keys` is configured in `config.toml`), and the network allowlist from `~/.config/sandy/config.toml` (falling back to the built-in defaults when it is absent) plus any extra `allow` entries from `<project>/.sandy/config.toml`;
   - a `/bin/sh -lc` interactive attach that `exec`s the agent CLI.

When the agent exits, the VM is destroyed and the CLI removes the bridge folder and port claim. The base snapshot and shared named volumes stay for the next launch; each VM’s writes to the base disk are discarded.
