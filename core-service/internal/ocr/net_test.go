package ocr

import (
	"encoding/binary"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/graph"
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
			n, err := graph.New(tensors, name, 3)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(filepath.Join(dir, "golden", name))
			if err != nil {
				t.Fatal(err)
			}
			block := func(at, from int) (*graph.Picture, int) {
				size := func(i int) int { return int(binary.LittleEndian.Uint32(raw[4*(at+i):])) }
				p := &graph.Picture{H: size(0), W: size(1), C: size(2)}
				p.V = make([]float32, p.H*p.W*p.C)
				for i := range p.V {
					p.V[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[from+4*i:]))
				}
				return p, from + 4*len(p.V)
			}
			in, end := block(0, 24)
			want, _ := block(3, end)
			got := n.Run(4, in)
			if got.H != want.H || got.W != want.W || got.C != want.C {
				t.Fatalf("%dx%dx%d, want %dx%dx%d", got.H, got.W, got.C, want.H, want.W, want.C)
			}
			if name != "find" {
				for at := 0; at < len(got.V); at += got.C {
					neural.Softmax(got.V[at : at+got.C])
				}
			}
			worst := 0.0
			for i := range got.V {
				worst = max(worst, math.Abs(float64(got.V[i]-want.V[i])))
			}
			t.Logf("worst difference %.2g", worst)
			if !(worst < 1e-3) {
				t.Fatalf("differs by %v", worst)
			}
		})
	}
}
