package circlecls

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"whatsapp-bridge-v2/internal/llmlog"
)

// The one adapter: Claude haiku through the agent sidecar
// (agent/extract-chunk.mjs: one question, one JSON answer, no tools). It
// uses the Claude subscription login (CLAUDE_BIN), never an API key.

// Runner spawns the sidecar with stdin and returns its stdout. The caller
// owns the spawning (it knows where the scripts live).
type Runner func(ctx context.Context, stdin, script string, args ...string) (string, error)

// Claude is the classifier on Claude.
type Claude struct {
	run   Runner
	model string
}

// DefaultModel is a small, fast model: the job is a short pick from a list.
const DefaultModel = "haiku"

// NewClaude builds the adapter. model "" means DefaultModel.
func NewClaude(run Runner, model string) *Claude {
	if model == "" {
		model = DefaultModel
	}
	return &Claude{run: run, model: model}
}

func (c *Claude) Name() string { return "claude:" + c.model }

const system = `You file one work task into the right circle. A circle is a
part of the user's business (a client, a project, a team). You get the task,
the chat it came from, and the circles you may choose from.

Rules:
- Choose a circle only when the task clearly belongs to it: the task text, the
  item lines or the chat name name the client, project or topic of that circle.
- A person can work in several circles. Do not choose a circle only because
  the person is in it.
- When no circle clearly fits, or two fit equally, answer circle_id 0.
- confidence is how sure you are, from 0 to 1. Use 0.8 or more only when you
  would bet on it.
- reason: one short sentence, in English.`

var schema = map[string]any{
	"type": "object",
	"properties": map[string]any{
		"circle_id":  map[string]any{"type": "integer"},
		"confidence": map[string]any{"type": "number"},
		"reason":     map[string]any{"type": "string"},
	},
	"required": []string{"circle_id", "confidence", "reason"},
}

// UserPrompt renders the input. Exported for tests and the cleanup tool.
func UserPrompt(in Input) string {
	var b strings.Builder
	b.WriteString("Task: " + in.TaskTitle + "\n")
	if len(in.Items) > 0 {
		b.WriteString("Items:\n")
		for _, it := range in.Items {
			b.WriteString("- " + it + "\n")
		}
	}
	switch in.ChatKind {
	case "group":
		b.WriteString("From the group chat: " + in.ChatName + "\n")
	case "dm":
		b.WriteString("From a direct chat with: " + in.ChatName + "\n")
	default:
		b.WriteString("From no chat (made by hand)\n")
	}
	if in.Shared {
		b.WriteString("This person works in each of the circles below.\n")
	}
	b.WriteString("\nCircles you may choose from:\n")
	for _, c := range in.Candidates {
		b.WriteString("- id " + strconv.FormatInt(c.ID, 10) + ": " + c.Path)
		if len(c.Keywords) > 0 {
			b.WriteString(" (keywords: " + strings.Join(c.Keywords, ", ") + ")")
		}
		if c.Notes != "" {
			b.WriteString(" — " + strings.ReplaceAll(c.Notes, "\n", " "))
		}
		b.WriteString("\n")
	}
	return b.String()
}

// Classify asks one question and reads one answer.
func (c *Claude) Classify(ctx context.Context, in Input) (Output, error) {
	var out Output
	if c.run == nil {
		return out, fmt.Errorf("no agent runner configured")
	}
	user := UserPrompt(in)
	payload, err := json.Marshal(map[string]any{
		"system": system, "user": user, "schema": schema, "model": c.model,
	})
	if err != nil {
		return out, err
	}
	tag := llmlog.From(ctx)
	started := time.Now()
	answer := ""
	record := func(err error) {
		llmlog.Record(llmlog.Call{
			RunID: tag.RunID, Service: "circles", Engine: "claude", Model: c.model,
			Kind: "circle_classify", ChatJID: tag.ChatJID, System: system, Prompt: user,
			Response: answer, Latency: time.Since(started), Attempt: 1, Err: err,
		})
	}
	raw, err := c.run(ctx, string(payload), "extract-chunk.mjs")
	answer = raw
	line := lastLine(raw)
	if err != nil && line == "" {
		err = fmt.Errorf("claude sidecar: %w", err)
		record(err)
		return out, err
	}
	if line == "" {
		err = fmt.Errorf("claude sidecar returned nothing")
		record(err)
		return out, err
	}
	if err := json.Unmarshal([]byte(line), &out); err != nil {
		err = fmt.Errorf("claude sidecar returned invalid JSON: %w", err)
		record(err)
		return out, err
	}
	record(nil)
	return out, nil
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if t := strings.TrimSpace(lines[i]); t != "" {
			return t
		}
	}
	return ""
}
