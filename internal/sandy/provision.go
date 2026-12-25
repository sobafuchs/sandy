package sandy

import (
	"context"
	"fmt"
)

// ProvisionAgent installs the agent's plugins and config into its named volumes.
func ProvisionAgent(ctx context.Context, host Host, profile string, agent Agent, assetsDir string, runArgs []string) error {
	sandbox, err := sandboxArgs(host, profile, agent, assetsDir)
	if err != nil {
		return err
	}

	args := []string{"run"}
	args = append(args, sandbox...)
	args = append(args, runArgs...)
	args = append(args, "--", "sh", "-lc", provisionScript(agent))

	host.Printf("Setting up %s...\n", agentTitle(agent))
	if err := host.RunNoInput(ctx, Cmd{Path: "msb", Args: args}); err != nil {
		return fmt.Errorf("%s setup failed, rerun this command", agentTitle(agent))
	}
	return nil
}

func agentTitle(agent Agent) string {
	if agent == AgentClaude {
		return "Claude"
	}
	return "OpenCode"
}
