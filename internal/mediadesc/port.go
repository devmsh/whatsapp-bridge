// Package mediadesc is the port for "describe one image". The model behind it
// changes often (Codex, then Claude Haiku, maybe a local model later), so the
// app only knows this small interface. Each engine is one file in adapters/.
package mediadesc

import "context"

// Describer turns one image file into a short text description.
type Describer interface {
	// Name is "engine:model", for logs and the status endpoint.
	Name() string
	// Describe reads the image at path and follows prompt. mime is the
	// image type ("image/jpeg"). An empty answer is an error.
	Describe(ctx context.Context, path, mime, prompt string) (string, error)
}
