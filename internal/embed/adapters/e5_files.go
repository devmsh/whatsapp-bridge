package adapters

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"time"
)

// downloadStall stops a download when no bytes arrive for this long, so a
// stalled connection cannot hang the worker and the next retry can run.
const downloadStall = 60 * time.Second

// downloadClient has a connect timeout and a header timeout. No total
// timeout: the big file may take a long time on a slow line. The stall
// timer in downloadFile covers a connection that stops sending.
var downloadClient = &http.Client{
	Transport: &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 30 * time.Second}).DialContext,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
		IdleConnTimeout:       90 * time.Second,
	},
}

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

// RemoveE5Small deletes the model files from dir, so the next try downloads
// them again. Used when the files are there but the model does not load.
func RemoveE5Small(dir string) {
	for name := range E5SmallFiles {
		os.Remove(filepath.Join(dir, name))
	}
}

// stallReader cancels the download when Read gets no bytes for a while.
type stallReader struct {
	r     io.Reader
	timer *time.Timer
}

func (s *stallReader) Read(p []byte) (int, error) {
	n, err := s.r.Read(p)
	if n > 0 {
		s.timer.Reset(downloadStall)
	}
	return n, err
}

func downloadFile(ctx context.Context, url, dst string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var stalled atomic.Bool
	timer := time.AfterFunc(downloadStall, func() { stalled.Store(true); cancel() })
	defer timer.Stop()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := downloadClient.Do(req)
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
	_, err = io.Copy(f, &stallReader{r: resp.Body, timer: timer})
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		if stalled.Load() {
			return fmt.Errorf("no data for %s: %w", downloadStall, err)
		}
		return err
	}
	return os.Rename(tmp, dst)
}
