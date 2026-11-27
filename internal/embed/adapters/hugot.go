// Package adapters holds the real embedding models behind the embed.Embedder
// port. This file is the ONLY place in the app that imports hugot.
package adapters

import (
	"context"
	"fmt"
	"sync"

	"github.com/knights-analytics/hugot"
	"github.com/knights-analytics/hugot/pipelines"

	"whatsapp-bridge-v2/internal/embed"
)

// E5SmallName is the model id saved next to each vector.
const E5SmallName = "multilingual-e5-small"

const (
	e5Dim      = 384
	e5Batch    = 32
	e5MaxRunes = 1000
	// e5 models want this prefix on every text that is stored and searched.
	e5Prefix = "passage: "
)

// Hugot runs multilingual-e5-small with hugot's pure Go backend (no cgo
// library to install). Build with GOEXPERIMENT=simd for about 10x speed.
type Hugot struct {
	mu   sync.Mutex // one batch at a time
	sess *hugot.Session
	pipe *pipelines.FeatureExtractionPipeline
}

var _ embed.Embedder = (*Hugot)(nil)

// NewHugot loads the model from dir (it needs model.onnx and the tokenizer
// files, see E5SmallFiles).
func NewHugot(ctx context.Context, dir string) (*Hugot, error) {
	sess, err := hugot.NewGoSession(ctx)
	if err != nil {
		return nil, fmt.Errorf("hugot session: %w", err)
	}
	pipe, err := hugot.NewPipeline(sess, hugot.FeatureExtractionConfig{
		ModelPath: dir,
		Name:      "e5-small",
		Options:   []hugot.FeatureExtractionOption{pipelines.WithNormalization()},
	})
	if err != nil {
		sess.Destroy()
		return nil, fmt.Errorf("hugot pipeline: %w", err)
	}
	return &Hugot{sess: sess, pipe: pipe}, nil
}

func (h *Hugot) Name() string { return E5SmallName }
func (h *Hugot) Dim() int     { return e5Dim }

// Embed adds the "passage: " prefix, cuts each text to 1000 runes and runs
// the model in batches of 32.
func (h *Hugot) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pipe == nil {
		return nil, fmt.Errorf("embedder is closed")
	}
	out := make([][]float32, 0, len(texts))
	for i := 0; i < len(texts); i += e5Batch {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		j := min(i+e5Batch, len(texts))
		batch := make([]string, 0, j-i)
		for _, t := range texts[i:j] {
			if r := []rune(t); len(r) > e5MaxRunes {
				t = string(r[:e5MaxRunes])
			}
			batch = append(batch, e5Prefix+t)
		}
		res, err := h.pipe.RunPipeline(ctx, batch)
		if err != nil {
			return nil, err
		}
		if len(res.Embeddings) != len(batch) {
			return nil, fmt.Errorf("model gave %d vectors for %d texts", len(res.Embeddings), len(batch))
		}
		out = append(out, res.Embeddings...)
	}
	return out, nil
}

func (h *Hugot) Close() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pipe = nil
	if h.sess == nil {
		return nil
	}
	err := h.sess.Destroy()
	h.sess = nil
	return err
}
