package adapters

import (
	"context"
	"fmt"
	"strings"
)

// CodexExec runs one Codex call with images attached. The API layer owns the
// Codex CLI (its semaphore and its log), so the adapter takes it as a func.
type CodexExec func(ctx context.Context, prompt string, imagePaths ...string) (string, error)

// Codex describes images with the local Codex CLI (ChatGPT subscription).
type Codex struct {
	exec  CodexExec
	model string
}

func NewCodex(exec CodexExec, model string) *Codex { return &Codex{exec: exec, model: model} }

func (c *Codex) Name() string {
	if c.model == "" {
		return "codex:default"
	}
	return "codex:" + c.model
}

func (c *Codex) Describe(ctx context.Context, path, _ string, prompt string) (string, error) {
	out, err := c.exec(ctx, prompt, path)
	if err != nil {
		return "", fmt.Errorf("codex vision failed: %v", err)
	}
	if strings.TrimSpace(out) == "" {
		return "", fmt.Errorf("codex vision: empty result")
	}
	return strings.TrimSpace(out), nil
}
