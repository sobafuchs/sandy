package sandy

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"
)

// externalPlugin adapts a user-configured executable to the Plugin interface
// using the JSON lifecycle protocol (base, provision, launch).
type externalPlugin struct {
	name string
	path string
	host Host
}

func (p *externalPlugin) Name() string  { return p.name }
func (p *externalPlugin) Title() string { return p.name }

type externalPluginInput struct {
	Plugin     string `json:"plugin"`
	Agent      string `json:"agent,omitempty"`
	AssetsDir  string `json:"assetsDir,omitempty"`
	ProjectDir string `json:"projectDir,omitempty"`
	CacheDir   string `json:"cacheDir,omitempty"`
}

func (p *externalPlugin) Base(assetsDir string) (BaseContribution, error) {
	var contribution BaseContribution
	err := p.invoke("base", externalPluginInput{
		Plugin:    p.name,
		AssetsDir: assetsDir,
	}, &contribution)
	return contribution, err
}

func (p *externalPlugin) Provision(agent Agent, assetsDir string) (ProvisionContribution, error) {
	var contribution ProvisionContribution
	err := p.invoke("provision", externalPluginInput{
		Plugin:    p.name,
		Agent:     string(agent),
		AssetsDir: assetsDir,
	}, &contribution)
	return contribution, err
}

func (p *externalPlugin) Launch(ctx LaunchContext) (LaunchContribution, error) {
	var contribution LaunchContribution
	err := p.invoke("launch", externalPluginInput{
		Plugin:     p.name,
		Agent:      string(ctx.Agent),
		ProjectDir: ctx.ProjectDir,
		CacheDir:   ctx.CacheDir,
	}, &contribution)
	return contribution, err
}

func (p *externalPlugin) invoke(lifecycle string, input externalPluginInput, contribution any) error {
	var stdin bytes.Buffer
	if err := json.NewEncoder(&stdin).Encode(input); err != nil {
		return fmt.Errorf("external plugin %q %s: encoding input: %w", p.name, lifecycle, err)
	}
	stdout, stderr, err := p.host.OutputWithInput(context.Background(), Cmd{
		Path: p.path,
		Args: []string{lifecycle},
	}, stdin.Bytes())
	diagnostics := string(stderr)
	if diagnostics != "" {
		if !strings.HasSuffix(diagnostics, "\n") {
			diagnostics += "\n"
		}
		p.host.PrintfErr("%s", diagnostics)
	}
	if err != nil {
		if detail := strings.TrimSpace(string(stderr)); detail != "" {
			return fmt.Errorf("external plugin %q %s failed: %w: %s", p.name, lifecycle, err, detail)
		}
		return fmt.Errorf("external plugin %q %s failed: %w", p.name, lifecycle, err)
	}

	decoder := json.NewDecoder(bytes.NewReader(stdout))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(contribution); err != nil {
		return fmt.Errorf("external plugin %q %s returned invalid JSON: %w", p.name, lifecycle, err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return fmt.Errorf("external plugin %q %s returned invalid JSON: trailing data", p.name, lifecycle)
	}
	return nil
}
