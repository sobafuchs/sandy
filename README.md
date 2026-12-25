# sandy

sandy is a works-out-of-the-box stupidly simple microsandbox environment designed for your AI agents. sandy prioritizes simplicity over
configuration and may not be the right tool for you if you have special use cases. sandy may be the right tool for you if:

- you use macOS
- you use Open Code or Claude Code (other providers may be supported in the future)
- you want to run your agents in a secure sandbox without worrying about configuration
- you don't want to use closed-source docker sandboxes

## Usage

```sh
sandy opencode .
sandy claude .
sandy opencode -v ../other:/workspace/other .
sandy help
```

The CLI uses the microsandbox Go SDK (`github.com/superradcompany/microsandbox/sdk/go`).

## Building

`sandy` unfortunately requires cgo (`CGO_ENABLED=1`, plus Xcode command line tools/clang on macOS). This is a requirement of the microsandbox Go SDK, not something sandy does directly: microsandbox's Go bindings call a bundled Rust FFI library (extracted and loaded at runtime) through a cgo bridge, so the SDK cannot be built with `CGO_ENABLED=0`.

## Configuration

Configuration lives in `$XDG_CONFIG_HOME/sandy/config.toml` (or `~/.config/sandy/config.toml`). If the file is absent, built-in defaults are used.

```toml
[base]
image = "jdxcode/mise:2026.12.16-debian"

[network]
policy = "public"
strict = false
allow = [
  "*.opencode.ai:tcp:443",
  "github.com:tcp:443",
  "github.com:tcp:22",
]
```

`base.image` controls the image used to build the shared `agent-base-<profile>` snapshot; it defaults to `jdxcode/mise:2026.12.16-debian`. Network entries use the microsandbox format: `"host"`, `"*.host"` (includes the host itself), or `"host:tcp:port"`. Entries in `network.allow` are merged with the built-in defaults (duplicates are dropped).

SSH keys are not forwarded by default. To forward keys from the host, add:

```toml
[ssh]
keys = ["~/.ssh/github", "~/.ssh/gitlab"]
```

## Architecture

sandy builds one warm `agent-base-<profile>` snapshot per profile and restores a fresh sandbox from it for each launch, layering the project, mounts, auth, network rules and agent state on top.

See [docs/architecture.md](docs/architecture.md) for the [architecture diagram](docs/architecture.svg) and the snapshot/sandbox lifecycle.
