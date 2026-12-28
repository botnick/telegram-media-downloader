package app

import (
	"context"
	"errors"
	"image"
	"math"
	"os/exec"
	"slices"
	"strconv"
	"time"

	"github.com/botnick/telegram-media-downloader/core-service/internal/faces"
	"github.com/botnick/telegram-media-downloader/core-service/internal/frames"
	"github.com/botnick/telegram-media-downloader/core-service/internal/seekbar"
)

// Without the address of a tgdl-faces container the server finds faces
// itself. Its numbers cannot be compared with those of the container: a scan
// looks again at files the other one has been through (see facesOther).

// facesBuiltInBytes is the size of a stored face of the built-in model; those
// of the container are longer.
const facesBuiltInBytes = 4 * faces.Size

// facesSamePerson is how close two faces of one video are for one of them to
// be enough.
const facesSamePerson = 0.9

type faceEye interface {
	Look(img image.Image, sure, smallest float64, threads int) ([]faces.Face, error)
	Rest()
}

var errNoFFmpegForFaces = errors.New("ffmpeg is not installed on the server")

// newFaceEye is replaced in tests.
var newFaceEye = func() faceEye { return &faces.Engine{} }

func (c *facesClient) builtIn() bool { return c.baseURL() == "" }

func (c *facesClient) builtInHealth() facesHealth {
	return facesHealth{OK: true, Ready: true, Model: faces.Model, Dim: faces.Size, ProvidersResolved: []string{"CPUExecutionProvider"}, Features: []string{}}
}

func (c *facesClient) look(img image.Image, p facesDetectParams) ([]detectedFace, error) {
	threads := 0
	if c.busy != nil && c.busy() {
		threads = 1
	}
	found, err := c.eye.Look(img, p.MinScore, float64(p.MinBoxPx), threads)
	if err != nil {
		return nil, err
	}
	var out []detectedFace
	for _, f := range found {
		if ratio := f.W / f.H; ratio >= p.ARRange[0] && ratio <= p.ARRange[1] {
			out = append(out, detectedFace{X: f.X, Y: f.Y, W: f.W, H: f.H, Score: f.Score, Embedding: f.Who, ExifOriented: true})
		}
	}
	return out, nil
}

// lookAtFiles is DetectBatch without the container.
func (c *facesClient) lookAtFiles(ctx context.Context, paths []string, p facesDetectParams, logf func(string, ...any)) ([]fileDetection, error) {
	out := make([]fileDetection, len(paths))
	for i, path := range paths {
		found, err := c.lookAtFile(ctx, path, p, logf)
		if ctx.Err() != nil {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out[i] = found
	}
	return out, nil
}

func (c *facesClient) lookAtFile(ctx context.Context, path string, p facesDetectParams, logf func(string, ...any)) (fileDetection, error) {
	// A picture can take hundreds of megabytes once it is open.
	select {
	case c.open <- struct{}{}:
		defer func() { <-c.open }()
	case <-ctx.Done():
		return fileDetection{}, nil
	}
	img, err := openPicture(ctx, path, seekbar.FFmpegPath())
	if err != nil {
		if ctx.Err() == nil {
			logf("%s: %v", path, err)
		}
		return fileDetection{}, nil
	}
	found, err := c.look(img, p)
	return fileDetection{faces: found, answered: err == nil}, err
}

// watch is DetectVideo without the container: the best view of each person.
func (c *facesClient) watch(ctx context.Context, path string, p facesDetectParams, maxFrames int, logf func(string, ...any)) (fileDetection, error) {
	ffmpeg := seekbar.FFmpegPath()
	if ffmpeg == "" {
		return fileDetection{}, errNoFFmpegForFaces
	}
	length, err := seekbar.ProbeDuration(ctx, path)
	if err != nil {
		length = 0 // unknown; ffmpeg decides whether the file is readable
	}
	video, err := frames.Open(ctx, ffmpeg, path, length, frames.Pick{Side: 4096, Every: 1, Most: maxFrames})
	if err != nil {
		return fileDetection{}, err
	}
	defer video.Close()
	var kept []detectedFace
	var before []byte
	worth := func(f detectedFace) float64 { return f.Score * math.Min(1, math.Min(f.W, f.H)/112) }
	for {
		img, second, err := video.Next()
		if err != nil {
			if ctx.Err() != nil {
				return fileDetection{}, nil
			}
			if len(kept) == 0 && before == nil {
				logf("%s: %v", path, err)
			}
			break // the end, or a file that cannot be read from here on
		}
		small := frames.Thumb(img)
		if before != nil && frames.Same(before, small) {
			continue
		}
		before = small
		found, err := c.look(img, p)
		if err != nil {
			return fileDetection{}, err
		}
		for _, f := range found {
			at := second
			f.FrameTimeSec = &at
			i := slices.IndexFunc(kept, func(k detectedFace) bool { return faceDistance(k.Embedding, f.Embedding) < facesSamePerson })
			switch {
			case i < 0:
				kept = append(kept, f)
			case worth(f) > worth(kept[i]):
				kept[i] = f
			}
		}
	}
	return fileDetection{faces: kept, answered: before != nil}, nil
}

func faceDistance(a, b []float32) float64 {
	sum := 0.0
	for i, v := range a {
		d := float64(v) - float64(b[i])
		sum += d * d
	}
	return math.Sqrt(sum)
}

// facesOther are the rows of faces whose numbers the model in use cannot
// compare with its own.
func (s *facesService) facesOther() string {
	if s.client.builtIn() {
		return `length(embedding) <> ` + strconv.Itoa(facesBuiltInBytes)
	}
	return `length(embedding) = ` + strconv.Itoa(facesBuiltInBytes)
}

// facesModelKey remembers which model is in use, and since when.
const facesModelKey = "tgdl_faces_model"

// lookAgain has a scan go through the files again whose faces another model
// found, once: some keep them, because this one finds nobody there. Their
// faces stay until then.
func (s *facesService) lookAgain(ctx context.Context) error {
	model := "container"
	if s.client.builtIn() {
		model = "built-in"
	}
	if _, err := s.app.db.Writer.ExecContext(ctx, `INSERT INTO kv(key,value,updated_at) VALUES(?,json_quote(?),?) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=excluded.updated_at WHERE value<>excluded.value`, facesModelKey, model, nowMillis()); err != nil {
		return err
	}
	res, err := s.app.db.Writer.ExecContext(ctx, `UPDATE downloads SET ai_indexed_at = NULL WHERE ai_indexed_at < (SELECT updated_at FROM kv WHERE key='`+facesModelKey+`') AND COALESCE(file_path,'')<>'' AND id IN (SELECT download_id FROM faces WHERE `+s.facesOther()+`)`)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		s.logf("faces scan: %d files were scanned with another model and are looked at again", n)
	}
	return nil
}

// videoFrame is one frame of a video, as large as it is.
func videoFrame(ctx context.Context, path string, second float64) (image.Image, error) {
	ffmpeg := seekbar.FFmpegPath()
	if ffmpeg == "" {
		return nil, errors.New("ffmpeg is not installed on the server")
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-nostdin", "-ss", strconv.FormatFloat(math.Max(0, second), 'f', 3, 64), "-i", path, "-frames:v", "1", "-c:v", "bmp", "-pix_fmt", "bgr24", "-f", "image2pipe", "pipe:1") // #nosec G204 -- the operator's ffmpeg, a path as one argument
	return decodeOutput(cmd)
}
