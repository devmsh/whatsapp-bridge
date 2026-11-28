package wa

import (
	"context"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"go.mau.fi/whatsmeow"

	waE2E "go.mau.fi/whatsmeow/proto/waE2E"
	waLog "go.mau.fi/whatsmeow/util/log"
	"whatsapp-bridge-v2/internal/db"
)

// MediaInfo holds metadata about a downloaded media file.
type MediaInfo struct {
	Type          string `json:"type"`
	Path          string `json:"path"`
	Mime          string `json:"mime"`
	Size          int    `json:"size"`
	Caption       string `json:"caption"`
	Filename      string `json:"filename"`
	ThumbnailPath string `json:"thumbnail_path,omitempty"`
	// SHA256 is the hex hash of the file (from WhatsApp's FileSHA256).
	SHA256 string `json:"sha256,omitempty"`
}

// MediaCopyFinder finds files that other messages already saved with the
// same hash. *db.Store implements it.
type MediaCopyFinder interface {
	MediaCopiesBySHA256(sha string) []db.MediaCopy
}

type mediaDesc struct {
	mediaType string
	subdir    string
	download  whatsmeow.DownloadableMessage
	mime      string
	caption   string
	filename  string
	size      uint64
	thumbnail []byte
	sha256    string // hex of the proto's FileSHA256, "" if missing
}

// DownloadMedia inspects a waE2E.Message and downloads any media it contains,
// subject to the given policy. Returns nil if no media is present. When the
// policy skips a file (disabled type or over the size cap), it returns
// metadata only (no Path) so the message still records that media exists.
//
// One file can come in many chats (forwards). When copies is not nil and
// another message already saved a file with the same hash that still exists
// on disk, we reuse that path and do not download again.
func DownloadMedia(wa *whatsmeow.Client, msg *waE2E.Message, msgID, baseDir string, policy MediaPolicy, copies MediaCopyFinder, log waLog.Logger) *MediaInfo {
	desc := detectMedia(msg)
	if desc == nil {
		return nil
	}

	metaOnly := &MediaInfo{Type: desc.mediaType, Mime: desc.mime, Size: int(desc.size),
		Caption: desc.caption, Filename: desc.filename, SHA256: desc.sha256}

	if !policy.allows(desc.mediaType) {
		log.Debugf("Media type %s disabled by policy, recording metadata only", desc.mediaType)
		return metaOnly
	}
	if cap := policy.maxBytes(); cap > 0 && desc.size > cap {
		log.Infof("Media %s over size cap (%d bytes), recording metadata only", desc.mediaType, desc.size)
		return metaOnly
	}

	dir := filepath.Join(baseDir, desc.subdir)

	if err := os.MkdirAll(dir, 0755); err != nil {
		log.Warnf("Failed to create media dir %s: %v", dir, err)
		return nil
	}

	ext := fileExtension(desc.filename, extensionFromMime(desc.mime))
	filePath := filepath.Join(dir, msgID+ext)

	// Idempotent: skip if already downloaded
	if _, err := os.Stat(filePath); err == nil {
		return &MediaInfo{Type: desc.mediaType, Path: filePath, Mime: desc.mime,
			Size: int(desc.size), Caption: desc.caption, Filename: desc.filename, SHA256: desc.sha256}
	}

	// Same file already saved by another message: point to it, no download.
	if info := reuseMediaCopy(desc, copies); info != nil {
		if info.ThumbnailPath == "" {
			info.ThumbnailPath = saveThumbnail(baseDir, msgID, desc.thumbnail)
		}
		log.Infof("Reused %s: %s (same file as another message)", desc.mediaType, info.Path)
		return info
	}

	if wa == nil {
		return metaOnly
	}
	data, err := wa.Download(context.Background(), desc.download)
	if err != nil {
		log.Warnf("Failed to download %s: %v", desc.mediaType, err)
		return metaOnly
	}

	if err := os.WriteFile(filePath, data, 0644); err != nil {
		log.Warnf("Failed to save %s: %v", filePath, err)
		return nil
	}

	info := &MediaInfo{
		Type: desc.mediaType, Path: filePath, Mime: desc.mime,
		Size: len(data), Caption: desc.caption, Filename: desc.filename, SHA256: desc.sha256,
	}

	// Save the thumbnail if the message has one
	info.ThumbnailPath = saveThumbnail(baseDir, msgID, desc.thumbnail)

	log.Infof("Saved %s: %s (%d bytes)", desc.mediaType, filePath, len(data))
	return info
}

// reuseMediaCopy returns a MediaInfo that points to a file another message
// already saved with the same hash, or nil when there is none on disk.
func reuseMediaCopy(desc *mediaDesc, copies MediaCopyFinder) *MediaInfo {
	if copies == nil || desc.sha256 == "" {
		return nil
	}
	for _, c := range copies.MediaCopiesBySHA256(desc.sha256) {
		fi, err := os.Stat(c.MediaPath)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		info := &MediaInfo{Type: desc.mediaType, Path: c.MediaPath, Mime: desc.mime,
			Size: int(fi.Size()), Caption: desc.caption, Filename: desc.filename, SHA256: desc.sha256}
		if c.ThumbnailPath != "" {
			if _, err := os.Stat(c.ThumbnailPath); err == nil {
				info.ThumbnailPath = c.ThumbnailPath
			}
		}
		return info
	}
	return nil
}

// saveThumbnail writes the small JPEG preview and returns its path, or "".
func saveThumbnail(baseDir, msgID string, thumb []byte) string {
	if len(thumb) == 0 {
		return ""
	}
	thumbDir := filepath.Join(baseDir, "thumbnails")
	os.MkdirAll(thumbDir, 0755)
	thumbPath := filepath.Join(thumbDir, msgID+".jpg")
	if err := os.WriteFile(thumbPath, thumb, 0644); err != nil {
		return ""
	}
	return thumbPath
}

func shaHex(b []byte) string {
	if len(b) == 0 {
		return ""
	}
	return hex.EncodeToString(b)
}

func detectMedia(msg *waE2E.Message) *mediaDesc {
	if msg == nil {
		return nil
	}
	if img := msg.GetImageMessage(); img != nil {
		return &mediaDesc{
			mediaType: "image", subdir: "images", download: img,
			mime: img.GetMimetype(), caption: img.GetCaption(),
			size: img.GetFileLength(), thumbnail: img.GetJPEGThumbnail(),
			sha256: shaHex(img.GetFileSHA256()),
		}
	}
	if vid := msg.GetVideoMessage(); vid != nil {
		return &mediaDesc{
			mediaType: "video", subdir: "videos", download: vid,
			mime: vid.GetMimetype(), caption: vid.GetCaption(),
			size: vid.GetFileLength(), thumbnail: vid.GetJPEGThumbnail(),
			sha256: shaHex(vid.GetFileSHA256()),
		}
	}
	if aud := msg.GetAudioMessage(); aud != nil {
		t := "audio"
		if aud.GetPTT() {
			t = "voice_note"
		}
		return &mediaDesc{
			mediaType: t, subdir: "audio", download: aud,
			mime: aud.GetMimetype(), size: aud.GetFileLength(),
			sha256: shaHex(aud.GetFileSHA256()),
		}
	}
	if doc := msg.GetDocumentMessage(); doc != nil {
		return &mediaDesc{
			mediaType: "document", subdir: "documents", download: doc,
			mime: doc.GetMimetype(), caption: doc.GetCaption(),
			filename: doc.GetFileName(), size: doc.GetFileLength(),
			thumbnail: doc.GetJPEGThumbnail(),
			sha256:    shaHex(doc.GetFileSHA256()),
		}
	}
	if stk := msg.GetStickerMessage(); stk != nil {
		return &mediaDesc{
			mediaType: "sticker", subdir: "stickers", download: stk,
			mime: stk.GetMimetype(), size: stk.GetFileLength(),
			sha256: shaHex(stk.GetFileSHA256()),
		}
	}
	return nil
}

func extensionFromMime(mime string) string {
	switch {
	case strings.Contains(mime, "jpeg"), strings.Contains(mime, "jpg"):
		return ".jpg"
	case strings.Contains(mime, "png"):
		return ".png"
	case strings.Contains(mime, "gif"):
		return ".gif"
	case strings.Contains(mime, "webp"):
		return ".webp"
	case strings.Contains(mime, "mp4"):
		return ".mp4"
	case strings.Contains(mime, "quicktime"):
		return ".mov"
	case strings.Contains(mime, "webm"):
		return ".webm"
	case strings.Contains(mime, "ogg"):
		return ".ogg"
	case strings.Contains(mime, "mpeg"):
		return ".mp3"
	case strings.Contains(mime, "m4a"):
		return ".m4a"
	case strings.Contains(mime, "pdf"):
		return ".pdf"
	default:
		return ".bin"
	}
}

// ContentFromMedia builds a text representation for messages that are pure media.
func ContentFromMedia(info *MediaInfo) string {
	if info == nil {
		return ""
	}
	if info.Caption != "" {
		return info.Caption
	}
	display := info.Filename
	if display == "" && info.Path != "" {
		display = info.Path
	}
	if display == "" {
		display = info.Type
	}
	return fmt.Sprintf("[%s:%s]", info.Type, display)
}

// fileExtension takes the extension from the sender's file name, but only
// when it is safe: letters and digits, at most 8 of them. The name comes from
// another phone, so "a./../../.env" must never become part of a path.
// Anything else falls back to the extension from the mime type.
func fileExtension(filename, fallback string) string {
	idx := strings.LastIndex(filename, ".")
	if idx < 0 {
		return fallback
	}
	ext := filename[idx+1:]
	if ext == "" || len(ext) > 8 {
		return fallback
	}
	for _, r := range ext {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			return fallback
		}
	}
	return "." + ext
}
