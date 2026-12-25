<p align="center">
  <img src="docs/sandy.svg" width="160" alt="Sandy mascot">
</p>

<h1 align="center">sandy</h1>

<p align="center">
  A stupidly simple microsandbox environment for your AI agents.
</p>

<p align="center">
  <a href="https://github.com/sobafuchs/sandy/actions/workflows/release.yaml"><img src="https://github.com/sobafuchs/sandy/actions/workflows/release.yaml/badge.svg" alt="Release workflow"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue.svg" alt="MIT license"></a>
</p>

sandy is a works-out-of-the-box stupidly simple microsandbox environment designed for your AI agents. sandy prioritizes simplicity over
configuration and may not be the right tool for you if you have special use cases. sandy may be the right tool for you if:

- you use macOS or Linux
- you use Open Code or Claude Code (other providers may be supported in the future)
- you want to run your agents in a secure sandbox without worrying about configuration
- you don't want to use closed-source docker sandboxes

## Usage

```sh
sandy opencode .
sandy claude .
sandy opencode -v ../other:/workspace/other .
sandy clean
sandy version
sandy help
```

`sandy clean` removes stale slot/port/bridge claims from killed runs and leftover build/provision/verify sandboxes. It never deletes agent config/auth volumes or the `agent-base` snapshot, and it does not install the microsandbox runtime if absent (sandboxes are then skipped). For a full reset, delete `~/.cache/sandy`.

The CLI uses the microsandbox Go SDK (`github.com/superradcompany/microsandbox/sdk/go`). The built-in Plannotator browser-preview plugin is disabled by default; enable it in `$XDG_CONFIG_HOME/sandy/config.toml` (or `~/.config/sandy/config.toml`) with `[plugins.plannotator] enabled = true`. When enabled on headless Linux, Plannotator URLs are printed as `Plannotator: <url>`; `$BROWSER` is honored when set.

## Installation

### Homebrew (prebuilt binary)

sandy can be installed with Homebrew (macOS arm64, Linux amd64/arm64):

```sh
brew tap sobafuchs/sandy https://github.com/sobafuchs/sandy
brew install sandy
```

The formula installs the prebuilt release binary, so you don't need Go or a C compiler.

### Prebuilt tarball (no Homebrew)

Download the tarball for your platform from the [v0.1.0 release](https://github.com/sobafuchs/sandy/releases/tag/v0.1.0) (`sandy_0.1.0_<os>_<arch>.tar.gz`, e.g. `sandy_0.1.0_linux_amd64.tar.gz`), extract it, and put the `sandy` binary on your `PATH`:

```sh
tar xzf sandy_0.1.0_linux_amd64.tar.gz
sudo install -m 0755 sandy /usr/local/bin/sandy # or anywhere else on your PATH
```

### Build from source (contributors only)

With Go 1.27 or newer and a C compiler (Xcode Command Line Tools on macOS or gcc/clang on Linux):

```sh
CGO_ENABLED=1 go install github.com/sobafuchs/sandy@latest
```

This puts the `sandy` binary in `$(go env GOPATH)/bin`, so make sure that directory is on your `PATH`. Or clone and build directly:

```sh
git clone https://github.com/sobafuchs/sandy.git
cd sandy
CGO_ENABLED=1 go build -trimpath -o sandy .
```

sandy supports macOS arm64 and Linux amd64/arm64. Building from source requires cgo (`CGO_ENABLED=1`, plus Xcode Command Line Tools/clang on macOS or gcc/clang on Linux). This is a requirement of the microsandbox Go SDK, not something sandy does directly: microsandbox's Go bindings call a bundled Rust FFI library (extracted and loaded at runtime) through a cgo bridge, so the SDK cannot be built with `CGO_ENABLED=0`. The prebuilt binaries above need no Go or C toolchain, but on Linux they still require KVM and glibc (musl/Alpine is unsupported).

## Configuration

Configuration lives in `$XDG_CONFIG_HOME/sandy/config.toml` (or `~/.config/sandy/config.toml`). If the file is absent, built-in defaults are used. Runtime state and caches stay inside sandy's own cache directory at `$XDG_CACHE_HOME/sandy` (or `~/.cache/sandy`).

```toml
[agents]
enabled = ["claude", "opencode"]

[resources]
cpus = 2
memory = "4G"

[base]
image = "jdxcode/mise:2026.12.16-debian"

[tools]
node = "24"
python = "3.15"
go = "1.27"
claude = "2"
opencode = "2"

# Plugins are disabled by default. Enable built-ins or external executables in
# user config. External plugins are trusted host code; see docs/plugins.md.
# [plugins.plannotator]
# enabled = true

# [plugins.myplugin]
# enabled = true
# path = "~/bin/sandy-myplugin"

# [git]
# config = "~/.gitconfig"

[mounts]
exclude = []

[network]
policy = "public"
strict = false
allow = [
  "*.opencode.ai:tcp:443",
  "github.com:tcp:443",
  "github.com:tcp:22",
]
```

`agents.enabled` controls which agent CLIs are installed in and allowed to launch from the base snapshot; it replaces the default list and defaults to both agents. `resources.cpus` and `resources.memory` control the CPU/RAM allocation for the base build, provisioning, verification, and launch VMs (defaults: 2 CPUs and 4G). `tools` controls the mise/npm version ranges installed into the base snapshot; defaults use compatible major/minor ranges rather than exact patch releases, and you can pin an exact version if needed. Individual `[tools]` entries override the built-in defaults, and omitted entries keep their defaults. `base.image` controls the image used to build the shared `agent-base` snapshot; it defaults to `jdxcode/mise:2026.12.16-debian`. `git.config` is optional and points to a host file copied to `/etc/gitconfig` inside each sandbox.

Plugins are disabled by default and are opted into with per-plugin sections in `$XDG_CONFIG_HOME/sandy/config.toml` (or `~/.config/sandy/config.toml`) such as `[plugins.plannotator] enabled = true`; omitted sections and `enabled = false` mean disabled, and unknown plugin names are rejected. Only user config and built-in defaults control plugin enablement: project `.sandy/config.toml` files cannot enable plugins. Enabling or disabling a plugin changes the base snapshot fingerprint, so `agent-base` is rebuilt to match the active plugins.

`mounts.exclude` is an optional list of glob patterns applied to all host bind mounts (the project `/workspace` mount and every `-v`/`--volume` bind mount). The built-in list is empty, so nothing is excluded by default, and a configured list replaces it. Patterns are matched relative to each bind mount's own root: `.env` and `.env.*` match that name at any depth, a trailing `/` (such as `secrets/`) matches directories only, patterns containing `/` (or a leading `/`) are anchored to the mount root, `*` and `?` match within one path segment, and `**` matches zero or more path segments. Excludes apply to the project `/workspace` bind mount and every extra host bind mount, never to named volumes. Only the user config is consulted, so a project's `.sandy/config.toml` cannot set or clear `mounts.exclude`.

Excludes are enforced inside the guest at launch by overmounting each existing matching path with an empty file or directory. This keeps host bind mounts live for all other paths and never modifies host files. It is best-effort: paths created on the host after launch are not masked, matching names may still appear in directory listings (with empty content), and a root process inside the guest could unmount the masks.

Network entries use `"host"`, `"*.host"` (includes the host itself), `"host:tcp:port"`, or an `http(s)://host[:port]/path` URL (normalized to its host and TCP port). Entries in `network.allow` are merged with the built-in defaults (duplicates are dropped).

A project can add extra network allow entries in `<project>/.sandy/config.toml` without changing the rest of your sandy configuration:

```toml
[network]
allow = ["api.example.com:tcp:443", "registry.internal.example:tcp:443"]
```

Project allow entries are merged with the user and built-in allowlists. Only `allow` is read from the project config; other settings in that file are ignored.

SSH keys are not forwarded by default. To forward keys from the host, add:

```toml
[ssh]
keys = ["~/.ssh/github", "~/.ssh/gitlab"]
```

## Architecture

sandy builds one warm `agent-base` snapshot and restores a fresh sandbox from it for each launch, layering the project, mounts, auth, network rules, enabled plugin contributions and agent state on top. Keeping a single shared `agent-base` snapshot (rather than one per agent/config) is an intentional shortcut to keep things simple for now; changing `[base]`, `[agents]`, `[tools]`, or enabled `[plugins]` rebuilds it.

See [docs/architecture.md](docs/architecture.md) for the [architecture diagram](docs/architecture.svg) and the snapshot/sandbox lifecycle.

## License

MIT
