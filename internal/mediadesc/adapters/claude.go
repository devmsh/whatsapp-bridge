package adapters

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"whatsapp-bridge-v2/internal/llmlog"
)

// AgentRunner spawns a Node sidecar in agent/ with stdin and returns stdout.
// The API layer owns the spawning: it strips ANTHROPIC_API_KEY (so the Claude
// subscription is used) and sets CLAUDE_BIN.
type AgentRunner func(ctx context.Context, stdin, script string) (string, error)

// Claude describes images with the Claude Agent SDK (agent/describe-image.mjs).
// The image goes in as an image block and Claude gets no tools.
type Claude struct {
	run   AgentRunner
	model string
}

func NewClaude(run AgentRunner, model string) *Claude { return &Claude{run: run, model: model} }

func (c *Claude) Name() string { return "claude:" + orDefault(c.model, "default") }

// maxImageBytes keeps the base64 image under the API's 5 MB limit.
const maxImageBytes = 3_500_000

// claudeMimes are the image types the API reads directly.
var claudeMimes = map[string]bool{
	"image/jpeg": true, "image/png": true, "image/gif": true, "image/webp": true,
}

func (c *Claude) Describe(ctx context.Context, path, mime, prompt string) (out string, err error) {
	if c.run == nil {
		return "", fmt.Errorf("no agent runner configured")
	}
	started := time.Now()
	defer func() {
		llmlog.Record(llmlog.Call{
			Service: "media", Engine: "claude", Model: orDefault(c.model, "default"),
			Kind: "describe", Prompt: prompt, System: "attached image:\n" + path,
			Response: out, Latency: time.Since(started), Attempt: 1, Err: err,
		})
	}()

	mime = strings.ToLower(strings.TrimSpace(mime))
	if i := strings.IndexByte(mime, ';'); i >= 0 {
		mime = strings.TrimSpace(mime[:i])
	}
	send := path
	if st, statErr := os.Stat(path); statErr != nil {
		return "", fmt.Errorf("image file: %w", statErr)
	} else if st.Size() > maxImageBytes || !claudeMimes[mime] {
		// Too big, or a type the API does not read (HEIC): make a smaller
		// JPEG with macOS sips first.
		small, cleanup, convErr := toSmallJPEG(ctx, path)
		if convErr != nil {
			return "", convErr
		}
		defer cleanup()
		send, mime = small, "image/jpeg"
	}

	payload, _ := json.Marshal(map[string]string{
		"path": send, "mime": mime, "prompt": prompt, "model": c.model,
	})
	raw, runErr := c.run(ctx, string(payload), "describe-image.mjs")
	out = strings.TrimSpace(raw)
	if runErr != nil {
		return "", fmt.Errorf("claude describe: %w", runErr)
	}
	if out == "" {
		return "", fmt.Errorf("claude describe: empty result")
	}
	return out, nil
}

func toSmallJPEG(ctx context.Context, path string) (string, func(), error) {
	dir, err := os.MkdirTemp("", "wa-img-*")
	if err != nil {
		return "", func() {}, err
	}
	cleanup := func() { os.RemoveAll(dir) }
	dst := filepath.Join(dir, "small.jpg")
	cmd := exec.CommandContext(ctx, "/usr/bin/sips", "-s", "format", "jpeg", "-Z", "1600", path, "--out", dst)
	if b, err := cmd.CombinedOutput(); err != nil {
		cleanup()
		return "", func() {}, fmt.Errorf("sips convert: %v: %s", err, strings.TrimSpace(string(b)))
	}
	return dst, cleanup, nil
}

func orDefault(v, d string) string {
	if v == "" {
		return d
	}
	return v
}
