# Architecture

![sandy architecture](architecture.svg)

sandy wraps the [microsandbox Go SDK](https://github.com/superradcompany/microsandbox/tree/main/sdk/go) under the hood. The CLI manages snapshots, volumes, network policy, mounts, ports, vsock routes and lifecycle through the SDK, and confines all runtime, cache and config files to sandy's own directories (`$XDG_CACHE_HOME/sandy` or `~/.cache/sandy`) without reading or writing global microsandbox state.

## Layers

1. **Host launcher (unprofiled).** On macOS, `sandy` claims the first free Plannotator port, creates the bridge folder with `.env` and `app.env` canaries, and re-executes itself under `sandbox-exec` with `deny-secrets.sb`. Keeping this step outside the profile lets it clean up the canary folder after the VM exits. Linux skips the host guard and runs the CLI directly.
2. **Sandboxed CLI.** On macOS the child process runs all microsandbox SDK work under `deny-secrets.sb`, so neither the CLI nor the runtime helpers it spawns can read or replace `.env`/`app.env` files in mounted folders. On Linux these files are not host-blocked for now.
3. **Base image build.** `agent-base` is built once from the configured base image (default `jdxcode/mise:2026.12.16-debian`, set via `[base] image` in `~/.config/sandy/config.toml`) in a temporary `agent-base-build` VM using the CPU/memory from `[resources]` (default 2 CPUs / 4 GiB). It installs the shared toolchain (Node, Python, Go, mise, Plannotator) using version ranges from `[tools]` in `config.toml`, plus the agent CLIs enabled by `[agents] enabled` (both `claude` and `opencode` by default), then records a content fingerprint in `/etc/agent-base-version` and captures a disk snapshot. A host stamp at `$XDG_CACHE_HOME/sandy/agent-base.sha256` (default `~/.cache/sandy/agent-base.sha256`) avoids rebuilding while the fingerprint matches. The snapshot contains no project files, credentials or auth state.
4. **Provisioning VM.** A VM restored from the base snapshot mounts only the shared named volumes. It installs the agent plugin/config into `claude-config`/`opencode-config` and prepares Plannotator config. OpenCode auth remains separate and is exported from the host at launch.
5. **Per-launch sandbox.** Each `sandy opencode .` or `sandy claude .` restores the head of `agent-base` into a fresh VM and layers the launch-specific state on top:
   - the chosen project folder at `/workspace`, extra `-v` mounts, and the Plannotator browser bridge;
   - shared named volumes (`go-path`, `go-cache`, `plannotator-data`, `mise-state` for mise trust/config state, agent config/cache, plus per-VM `opencode-data-<vm>` and `opencode-state-<vm>` for OpenCode);
   - guest files copied in (`/etc/gitconfig` from the file configured in `config.toml`, `/etc/opencode-auth.json` for OpenCode);
   - published loopback ports, the host SSH agent over vsock (only when `[ssh] keys` is configured in `config.toml`), and the network allowlist from `~/.config/sandy/config.toml` (falling back to the built-in defaults when it is absent) plus any extra `allow` entries from `<project>/.sandy/config.toml`;
   - a `/bin/sh -lc` interactive attach that `exec`s the agent CLI.

When the agent exits, the child destroys the VM and the parent removes the bridge folder and port claim. The base snapshot and shared named volumes stay for the next launch; each VM’s writes to the base disk are discarded.
