package speech

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// File is a model as it is downloaded: always these exact bytes.
type File struct {
	Name   string
	URL    string
	Size   int64
	SHA256 string
}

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
func (e *Engine) Missing(files []File) (missing []File) {
	for _, f := range files {
		if info, err := os.Stat(filepath.Join(e.dir, f.Name)); err != nil || info.Size() != f.Size {
			missing = append(missing, f)
		}
	}
	return missing
}

// Remove deletes the models of every pack.
func (e *Engine) Remove() error {
	e.Rest()
	return os.RemoveAll(e.dir)
}

// stalled ends a download that brings nothing for this long.
const stalled = time.Minute

// Fetch downloads a model. What an earlier try left is continued. progress
// hears how many bytes are there.
func (e *Engine) Fetch(ctx context.Context, client *http.Client, f File, progress func(done int64)) error {
	if err := os.MkdirAll(e.dir, 0o700); err != nil {
		return err
	}
	path := filepath.Join(e.dir, f.Name)
	part := path + ".part"
	file, err := os.OpenFile(part, os.O_CREATE|os.O_RDWR, 0o600) // #nosec G304 -- a fixed name in the app's data directory
	if err != nil {
		return err
	}
	defer file.Close()
	sum := sha256.New()
	have, err := io.Copy(sum, file)
	if err != nil {
		return err
	}
	if have > f.Size {
		have = 0
	}
	if have < f.Size {
		if have, err = e.download(ctx, client, f, file, sum, have, progress); err != nil {
			return err
		}
	}
	if have != f.Size || hex.EncodeToString(sum.Sum(nil)) != f.SHA256 {
		_ = file.Close()
		_ = os.Remove(part)
		return errors.New("the download arrived damaged and starts again")
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(part, path)
}

type hasher interface {
	io.Writer
	Reset()
}

func (e *Engine) download(ctx context.Context, client *http.Client, f File, file *os.File, sum hasher, have int64, progress func(int64)) (int64, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	watch := time.AfterFunc(stalled, cancel)
	defer watch.Stop()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, f.URL, nil)
	if err != nil {
		return have, err
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	res, err := client.Do(req)
	if err != nil {
		return have, err
	}
	defer res.Body.Close()
	switch {
	case have > 0 && res.StatusCode == http.StatusPartialContent:
	case res.StatusCode == http.StatusOK:
		have = 0
		sum.Reset()
	default:
		return have, fmt.Errorf("the download of the speech model failed: %s", res.Status)
	}
	if err := file.Truncate(have); err != nil {
		return have, err
	}
	if _, err := file.Seek(have, io.SeekStart); err != nil {
		return have, err
	}
	progress(have)
	buf := make([]byte, 1<<18)
	body := io.LimitReader(res.Body, f.Size-have+1)
	for {
		n, err := body.Read(buf)
		if n > 0 {
			watch.Reset(stalled)
			if _, err := file.Write(buf[:n]); err != nil {
				return have, err
			}
			_, _ = sum.Write(buf[:n])
			have += int64(n)
			progress(have)
		}
		if err == io.EOF {
			return have, nil
		}
		if err != nil {
			return have, fmt.Errorf("the download of the speech model stopped: %w", err)
		}
	}
}
