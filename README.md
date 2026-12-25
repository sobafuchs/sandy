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

## Architecture

sandy builds one warm `agent-base-<profile>` snapshot per profile and restores a fresh sandbox from it for each launch, layering the project, mounts, auth, network rules and agent state on top.

See [docs/architecture.md](docs/architecture.md) for the [architecture diagram](docs/architecture.svg) and the snapshot/sandbox lifecycle.
