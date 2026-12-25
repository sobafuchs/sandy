# overview

# high-level

- based on [microsandbox](https://docs.microsandbox.dev)
- sandy assumes an incredibly simple `sandy.toml` at `$XDG_CONFIG_HOME`, assumes `~/.config/sandy/config.toml` if not present.
- default allowlist in sandy/config.toml for microsandbox allows network requests to/from: claude, open code, github, gitlab, googlestorageapis.

# microsandbox architecture
- multiple vms can run simultaneously, each with its own state so sqlite doesn't corrupt

# package structure
- all non-exposed code goes into `internal/`.
- packages inside `internal/` should not import from one another.
- prefer flat package structure to `internal/`. Nested folders should only be used after consulting with me.
- I/O should be contained to entrypoint. Everything below uses an interface, which is fulfilled by I/O bound dependencies in DI.

# git

- always use a git worktree for each branch
- prefer concise commit messages. use commit messages for explaining a lot of things instead of comments
