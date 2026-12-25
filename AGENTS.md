# sandy

sandy is a simple microsandbox-based environment for running OpenCode and Claude Code
in microVMs. It is built on microsandbox.

## Configuration

- User config lives at `$XDG_CONFIG_HOME/sandy/config.toml`, falling back to
  `~/.config/sandy/config.toml`.
- Built-in defaults live in `internal/assets/config.toml`; user values override or
  extend them according to each section's documented behavior.
- The default network allowlist permits the agents and their dependencies
  (Claude, OpenCode, GitHub, GitLab, npm/PyPI, Go, Debian, mise). Edit with care.

## Architecture

- Multiple VMs can run simultaneously; each VM has isolated state and volumes so
  databases such as SQLite do not corrupt across runs.
- Host I/O and microsandbox SDK integration live in the root `main` package
  (`main.go`, `microsandbox.go`).

## Package structure

- All non-entrypoint code lives in a single flat package under `internal/`.
- Prefer a flat structure inside `internal/`; do not add nested packages without asking.
- Packages under `internal/` should not import one another.
- Keep I/O at the entrypoint. Code under `internal/` uses interfaces implemented by
  the entrypoint via dependency injection.

## Development

- cgo is required because the microsandbox Go SDK wraps a bundled Rust FFI library.
- Run `mise run test` and `mise run lint` before finishing.

## Git

- Always create branches in git worktrees under `.worktrees/`.
- After `git worktree add`, rewrite both worktree pointers to relative paths:
  `.worktrees/<name>/.git` should contain
  `gitdir: ../../.git/worktrees/<name>` and
  `.git/worktrees/<name>/gitdir` should contain `.worktrees/<name>/.git`.
  Otherwise Git writes the sandbox's absolute `/workspace` paths, which are
  broken on the host.
- Use concise commit messages; explain non-obvious decisions in the commit body rather
  than in code comments.
