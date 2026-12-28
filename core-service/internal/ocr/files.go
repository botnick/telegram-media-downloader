package ocr

import (
	"context"
	"net/http"
	"os"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
)

// .github/workflows/release-text-model.yml puts them there.
const published = "https://github.com/botnick/telegram-media-downloader/releases/download/text-model-v1/"

// PP-OCR by PaddlePaddle and OpenThai OCR by iApp, both Apache-2.0, packed by
// tools/text-model/pack.py.
var (
	thaiFile = modelfile.File{ // finds the lines, too
		Name:   "text-th-en.safetensors",
		URL:    published + "text-th-en.safetensors",
		Size:   11924880,
		SHA256: "f7c52b8f010522d00023f1b00de0d437d8186566e1d8ed0de05fa62fd1c2e8cf",
	}
	manyFile = modelfile.File{
		Name:   "text-many.safetensors",
		URL:    published + "text-many.safetensors",
		Size:   21255952,
		SHA256: "5f12773a0270b96a9db13177e5d00749d059ade71ee47a24e9db95be0450793a",
	}
	scriptsFile = modelfile.File{ // Cyrillic, Korean, Arabic, Devanagari, Tamil, Telugu, Greek
		Name:   "text-scripts.safetensors",
		URL:    "https://github.com/botnick/telegram-media-downloader/releases/download/text-model-v2/text-scripts.safetensors",
		Size:   60586052,
		SHA256: "a15b03e51c4074e2eaea41698c689ec46774ac3fc4fd0d79aa59ec6b555e4765",
	}
)

// Files are the models of a pack; nil for a pack that does not exist.
func Files(pack string) []modelfile.File {
	switch pack {
	case ThaiEnglish:
		return []modelfile.File{thaiFile}
	case Every:
		return []modelfile.File{thaiFile, manyFile, scriptsFile}
	}
	return nil
}

// Size is how much a pack downloads.
func Size(pack string) (total int64) {
	for _, f := range Files(pack) {
		total += f.Size
	}
	return total
}

// Missing are the models of a pack that are not on disk yet.
func (e *Engine) Missing(files []modelfile.File) []modelfile.File {
	return modelfile.Missing(e.dir, files)
}

// Fetch downloads a model. What an earlier try left is continued. progress
// hears how many bytes are there.
func (e *Engine) Fetch(ctx context.Context, client *http.Client, f modelfile.File, progress func(done int64)) error {
	return modelfile.Fetch(ctx, client, e.dir, f, progress)
}

// Remove deletes the models of every pack.
func (e *Engine) Remove() error {
	e.Rest()
	return os.RemoveAll(e.dir)
}
