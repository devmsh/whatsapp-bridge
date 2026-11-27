// Package embed turns message text into vectors (lists of numbers that hold
// the meaning of the text), and scores how much a vector looks like meeting
// talk.
//
// This file is the port: a small interface the app owns. The real model lives
// in adapters/ (today: hugot with multilingual-e5-small). To change the model,
// write a new adapter. Nothing else in the app needs to change.
package embed

import (
	"context"
	"encoding/binary"
	"math"
)

// Embedder gives each text one vector. Plain data in, plain data out.
type Embedder interface {
	// Name is the model id saved next to each vector, for example
	// "multilingual-e5-small". Vectors from different models never mix.
	Name() string
	// Dim is the length of each vector.
	Dim() int
	// Embed returns one vector per text, in the same order. The adapter adds
	// any prefix the model needs and cuts long text.
	Embed(ctx context.Context, texts []string) ([][]float32, error)
	// Close frees the model.
	Close() error
}

// EncodeVec packs a vector as float32 little-endian bytes, for a SQLite BLOB.
func EncodeVec(v []float32) []byte {
	b := make([]byte, 4*len(v))
	for i, f := range v {
		binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(f))
	}
	return b
}

// DecodeVec is the reverse of EncodeVec. It returns nil for bad input.
func DecodeVec(b []byte) []float32 {
	if len(b) == 0 || len(b)%4 != 0 {
		return nil
	}
	v := make([]float32, len(b)/4)
	for i := range v {
		v[i] = math.Float32frombits(binary.LittleEndian.Uint32(b[i*4:]))
	}
	return v
}
