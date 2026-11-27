package adapters

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
)

// e5SmallBaseURL is where the ONNX copy of the model lives on Hugging Face.
const e5SmallBaseURL = "https://huggingface.co/Xenova/multilingual-e5-small/resolve/main/"

// E5SmallFiles maps each file name in the model folder to its path in the
// Hugging Face repo.
var E5SmallFiles = map[string]string{
	"config.json":             "config.json",
	"special_tokens_map.json": "special_tokens_map.json",
	"tokenizer.json":          "tokenizer.json",
	"tokenizer_config.json":   "tokenizer_config.json",
	"model.onnx":              "onnx/model.onnx", // about 470 MB
}

// E5SmallReady reports whether every model file is in dir.
func E5SmallReady(dir string) bool {
	for name := range E5SmallFiles {
		fi, err := os.Stat(filepath.Join(dir, name))
		if err != nil || fi.Size() == 0 {
			return false
		}
	}
	return true
}

// DownloadE5Small fetches the missing model files into dir. Each file goes to
// a temp name first and is renamed when complete, so a cut download never
// looks like a ready model.
func DownloadE5Small(ctx context.Context, dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, remote := range E5SmallFiles {
		dst := filepath.Join(dir, name)
		if fi, err := os.Stat(dst); err == nil && fi.Size() > 0 {
			continue
		}
		if err := downloadFile(ctx, e5SmallBaseURL+remote, dst); err != nil {
			return fmt.Errorf("download %s: %w", name, err)
		}
	}
	return nil
}

func downloadFile(ctx context.Context, url, dst string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	tmp := dst + ".part"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(f, resp.Body)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, dst)
}
