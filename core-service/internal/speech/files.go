package speech

import (
	"context"
	"net/http"
	"os"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
)

// File is a model as it is downloaded.
type File = modelfile.File

// .github/workflows/release-speech-model.yml puts them there.
const published = "https://github.com/botnick/telegram-media-downloader/releases/download/speech-model-v1/"

var (
	// PoopeyASR by Paxa Labs, CC BY-SA 4.0. Packed by
	// tools/speech-model/pack.py: the same weights at one byte each.
	syllableFile = File{
		Name:   "poopeyasr-50m-int8.safetensors",
		URL:    published + "poopeyasr-50m-int8.safetensors",
		Size:   56905168,
		SHA256: "daf49d7df4e6c1013e142fce7471e72eaad8c02f2104273cc591a8b9e280e6a1",
	}
	// Whisper small by OpenAI, MIT, packed by the whisper.cpp project.
	whisperFile = File{
		Name:   "ggml-small-q5_1.bin",
		URL:    published + "ggml-small-q5_1.bin",
		Size:   190085487,
		SHA256: "ae85e4a935d7a567bd102fe55afc16bb595bdb618e11b2fc7591bc08120411bb",
	}
)

// Files are the models of a pack; nil for a pack that does not exist.
func Files(pack string) []File {
	switch pack {
	case ThaiEnglish:
		return []File{syllableFile}
	case Every:
		return []File{syllableFile, whisperFile}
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
func (e *Engine) Missing(files []File) []File { return modelfile.Missing(e.dir, files) }

// Remove deletes the models of every pack.
func (e *Engine) Remove() error {
	e.Rest()
	return os.RemoveAll(e.dir)
}

// Fetch downloads a model. What an earlier try left is continued. progress
// hears how many bytes are there.
func (e *Engine) Fetch(ctx context.Context, client *http.Client, f File, progress func(done int64)) error {
	return modelfile.Fetch(ctx, client, e.dir, f, progress)
}
