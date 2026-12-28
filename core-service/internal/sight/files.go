package sight

import (
	"context"
	"net/http"
	"os"

	"github.com/botnick/telegram-media-downloader/core-service/internal/modelfile"
)

// Standard is the only pack there is.
const Standard = "standard"

// How close a sentence and a picture are for a match, and how much less than
// the closest picture another one may be. Of 3600 photos described in five
// languages, 19 of 20 are this close to their description; what is no match is
// at 0.16 and below, mostly.
const (
	WordsLeast = 0.17
	WordsBelow = 0.055
	// Among the pictures of somebody the words only have to choose: 9 of 10
	// that show it are this close.
	WordsAmong = 0.125
)

// .github/workflows/release-sight-model.yml puts them there.
const published = "https://github.com/botnick/telegram-media-downloader/releases/download/sight-model-v1/"

// CLIP ViT-B/32 with XLM-RoBERTa base by LAION, MIT, packed by
// tools/sight-model/pack.py.
var (
	pictureFile = modelfile.File{
		Name:   "sight-pictures.safetensors",
		URL:    published + "sight-pictures.safetensors",
		Size:   96942824,
		SHA256: "762538f5cc87e2147b5d11ac4a8b665ef7f5fa243b6a7d581fe7100cc450b134",
	}
	wordsFile = modelfile.File{
		Name:   "sight-words.safetensors",
		URL:    published + "sight-words.safetensors",
		Size:   189005172,
		SHA256: "dcdb14306fbd086e97b8602c361c002431bde131f467b86511bcf4dc07b9159b",
	}
)

// Files are the models of a pack; nil for a pack that does not exist.
func Files(pack string) []modelfile.File {
	if pack == Standard {
		return []modelfile.File{pictureFile, wordsFile}
	}
	return nil
}

// Missing are the models that are not on disk yet.
func (e *Engine) Missing(files []modelfile.File) []modelfile.File {
	return modelfile.Missing(e.dir, files)
}

// Fetch downloads a model. What an earlier try left is continued. progress
// hears how many bytes are there.
func (e *Engine) Fetch(ctx context.Context, client *http.Client, f modelfile.File, progress func(done int64)) error {
	return modelfile.Fetch(ctx, client, e.dir, f, progress)
}

// Remove deletes the models.
func (e *Engine) Remove() error {
	e.mu.Lock()
	e.eye, e.words = nil, nil
	e.mu.Unlock()
	return os.RemoveAll(e.dir)
}

// Shows is how close a picture has to be to words that somebody relies on:
// "less" sure, as usual, or "more". Of 1700 photos with 39 kinds of things on
// them, asked for in English and Thai, 6, 8 and 9 or 10 of 10 found are right,
// and 7, 5 and 3 of 10 that show it are found.
func Shows(sure string) float32 {
	switch sure {
	case "less":
		return 0.175
	case "more":
		return 0.216
	}
	return 0.195
}
