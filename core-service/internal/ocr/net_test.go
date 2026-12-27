package ocr

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

// TGDL_TEXT_MODELS is a folder with the packed models and, in golden, what
// onnxruntime computes with the original ones.
func models(t testing.TB) string {
	dir := os.Getenv("TGDL_TEXT_MODELS")
	if dir == "" {
		t.Skip("TGDL_TEXT_MODELS is not set")
	}
	return dir
}

func TestSameAsOriginal(t *testing.T) {
	dir := models(t)
	for name, file := range map[string]string{"find": thaiFile.Name, "photo": thaiFile.Name, "print": thaiFile.Name, "many": manyFile.Name} {
		t.Run(name, func(t *testing.T) {
			tensors, err := neural.ReadTensors(filepath.Join(dir, file))
			if err != nil {
				t.Fatal(err)
			}
			n, err := newNet(tensors, name, 3)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "golden", name))
			if err != nil {
				t.Fatal(err)
			}
			block := func(at, from int) (*picture, int) {
				size := func(i int) int { return int(binary.LittleEndian.Uint32(raw[4*(at+i):])) }
				p := &picture{h: size(0), w: size(1), c: size(2)}
				p.v = make([]float32, p.h*p.w*p.c)
				for i := range p.v {
					p.v[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[from+4*i:]))
				}
				return p, from + 4*len(p.v)
			}
			in, end := block(0, 24)
			want, _ := block(3, end)
			got := n.run(4, in)
			if got.h != want.h || got.w != want.w || got.c != want.c {
				t.Fatalf("%dx%dx%d, want %dx%dx%d", got.h, got.w, got.c, want.h, want.w, want.c)
			}
			if name != "find" {
				for at := 0; at < len(got.v); at += got.c {
					neural.Softmax(got.v[at : at+got.c])
				}
			}
			worst := 0.0
			for i := range got.v {
				worst = max(worst, math.Abs(float64(got.v[i]-want.v[i])))
			}
			t.Logf("worst difference %.2g", worst)
			if !(worst < 1e-3) {
				t.Fatalf("differs by %v", worst)
			}
		})
	}
}
