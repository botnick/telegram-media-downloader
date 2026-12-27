package ocr

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"math"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/botnick/telegram-media-downloader/core-service/internal/neural"
)

var random = rand.New(rand.NewPCG(7, 8))

func randoms(n int) []float32 {
	out := make([]float32, n)
	for i := range out {
		out[i] = random.Float32()*2 - 1
	}
	return out
}

// model writes a safetensors file with the steps under the name "n".
func model(t *testing.T, steps string, tensors map[string][]float32, shapes map[string][]int) *neural.Tensors {
	t.Helper()
	head, body := map[string]any{"__metadata__": map[string]string{"n": steps}}, []byte{}
	for name, values := range tensors {
		from := len(body)
		for _, v := range values {
			body = binary.LittleEndian.AppendUint32(body, math.Float32bits(v))
		}
		head[name] = map[string]any{"dtype": "F32", "shape": shapes[name], "data_offsets": []int{from, len(body)}}
	}
	text, err := json.Marshal(head)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "m")
	if err := os.WriteFile(path, append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(text))), text...), body...), 0o600); err != nil {
		t.Fatal(err)
	}
	read, err := neural.ReadTensors(path)
	if err != nil {
		t.Fatal(err)
	}
	return read
}

// A convolution computed place by place, as it is defined.
func slowly(x *picture, h, w, out int, weight func(o, ky, kx, c int) float32, bias []float32, size, stride [2]int, pad [4]int) []float32 {
	y := make([]float32, 0, h*w*out)
	for r := range h {
		for k := range w {
			for o := range out {
				sum := bias[o]
				for ky := range size[0] {
					for kx := range size[1] {
						py, px := r*stride[0]-pad[0]+ky, k*stride[1]-pad[1]+kx
						if py < 0 || px < 0 || py >= x.h || px >= x.w {
							continue
						}
						for c := range x.c {
							sum += x.v[(py*x.w+px)*x.c+c] * weight(o, ky, kx, c)
						}
					}
				}
				y = append(y, sum)
			}
		}
	}
	return y
}

func TestConvolutions(t *testing.T) {
	const h, w, c, out = 9, 11, 20, 21
	x := &picture{h, w, c, randoms(h * w * c)}
	weights, bias := randoms(out*3*3*c), randoms(out)
	n, err := newNet(model(t, `[{"op":"conv","in":[0],"channels":21,"size":[3,3],"stride":[2,1],"pad":[1,1,1,1]}]`,
		map[string][]float32{"n.1.weight": weights, "n.1.bias": bias}, nil), "n", c)
	if err != nil {
		t.Fatal(err)
	}
	got := n.run(3, &picture{h, w, c, slices.Clone(x.v)})
	want := slowly(x, 5, 11, out, func(o, ky, kx, i int) float32 { return weights[((o*3+ky)*3+kx)*c+i] }, bias, [2]int{3, 3}, [2]int{2, 1}, [4]int{1, 1, 1, 1})
	compare(t, "conv", got, 5, 11, out, want)

	weights, bias = randoms(5*5*c), randoms(c)
	n, err = newNet(model(t, `[{"op":"depth","in":[0],"size":[5,5],"stride":[1,2],"pad":[2,2,2,2]}]`,
		map[string][]float32{"n.1.weight": weights, "n.1.bias": bias}, nil), "n", c)
	if err != nil {
		t.Fatal(err)
	}
	got = n.run(3, &picture{h, w, c, slices.Clone(x.v)})
	want = slowly(x, 9, 6, c, func(o, ky, kx, i int) float32 {
		if o != i {
			return 0
		}
		return weights[(ky*5+kx)*c+i]
	}, bias, [2]int{5, 5}, [2]int{1, 2}, [4]int{2, 2, 2, 2})
	compare(t, "depth", got, 9, 6, c, want)
}

func compare(t *testing.T, what string, got *picture, h, w, c int, want []float32) {
	t.Helper()
	if got.h != h || got.w != w || got.c != c {
		t.Fatalf("%s: %dx%dx%d, want %dx%dx%d", what, got.h, got.w, got.c, h, w, c)
	}
	for i := range want {
		if math.Abs(float64(got.v[i]-want[i])) > 1e-4 {
			t.Fatalf("%s: value %d is %v, want %v", what, i, got.v[i], want[i])
		}
	}
}

func TestDamagedNets(t *testing.T) {
	for _, steps := range []string{``, `[]`, `{`, `[{"op":"relu"}]`, `[{"op":"relu","in":[1]}]`, `[{"op":"new","in":[0]}]`, `[{"op":"conv","in":[0]}]`,
		`[{"op":"conv","in":[0],"channels":4,"size":[1,1],"stride":[1,1]}]`, `[{"op":"depth","in":[0],"size":[3,3],"stride":[1,1]}]`,
		`[{"op":"attend","in":[0],"heads":2}]`, `[{"op":"average","in":[0]}]`, `[{"op":"enlarge","in":[0]}]`, `[{"op":"add","in":[0]}]`} {
		if _, err := newNet(model(t, steps, nil, nil), "n", 3); err == nil {
			t.Errorf("%s was taken", steps)
		}
	}
}

func TestGelu(t *testing.T) {
	line := []float32{-20, -8, -3, -0.5, 0, 0.5, 3, 7.99, 8, 20}
	want := make([]float32, len(line))
	for i, v := range line {
		want[i] = float32(float64(v) / 2 * math.Erfc(-float64(v)/math.Sqrt2))
	}
	(&step{Op: "gelu"}).curve(line)
	for i := range line {
		if math.Abs(float64(line[i]-want[i])) > 1e-5 {
			t.Errorf("gelu %d is %v, want %v", i, line[i], want[i])
		}
	}
}

// A slanted bar gives a box around it that is as slanted.
func TestMarks(t *testing.T) {
	m := &picture{h: 120, w: 200, c: 1, v: make([]float32, 120*200)}
	for x := 40; x < 160; x++ {
		middle := 50 + (x-40)/6
		for y := middle - 5; y <= middle+5; y++ {
			m.v[y*200+x] = 0.9
		}
	}
	m.v[5*200+5] = 0.9 // a speck
	boxes := marks(m)
	if len(boxes) != 1 {
		t.Fatalf("%d boxes", len(boxes))
	}
	b := boxes[0]
	if slant := (b[1].Y - b[0].Y) / (b[1].X - b[0].X); math.Abs(slant-1.0/6) > 0.03 {
		t.Errorf("slant %v in %v", slant, b)
	}
	if b[0].X > 40 || b[0].X < 25 || b[1].X < 159 || b[2].Y < b[1].Y || b[3].Y < b[0].Y || b[3].X > b[2].X {
		t.Errorf("box %v", b)
	}
}

func TestCutAndResize(t *testing.T) {
	p := &grid[uint8]{h: 20, w: 40, c: 3, v: make([]uint8, 20*40*3)}
	for i := range p.v {
		p.v[i] = uint8(i / 3 % 40) // brighter to the right
	}
	piece := cut(p, Box{{10, 5}, {30, 5}, {30, 15}, {10, 15}})
	if piece.h != 10 || piece.w != 20 || math.Abs(float64(piece.v[0]-10)) > 0.01 || math.Abs(float64(piece.v[19*3]-29)) > 0.01 {
		t.Errorf("%dx%d from %v to %v", piece.h, piece.w, piece.v[0], piece.v[19*3])
	}
	flat := turned(piece)
	if flat.h != 20 || flat.w != 10 || flat.v[0] != piece.v[19*3] {
		t.Errorf("turned: %dx%d, %v", flat.h, flat.w, flat.v[0])
	}
	small, large := resize(2, p, 5, 10), resize(2, p, 40, 80)
	if math.Abs(float64(small.v[0]-1.5)) > 1e-4 || math.Abs(float64(small.v[9*3]-37.5)) > 1e-4 {
		t.Errorf("smaller: %v to %v", small.v[0], small.v[9*3])
	}
	if large.v[0] != 0 || large.v[79*3] != 39 || math.Abs(float64(large.v[40*3]-19.75)) > 1e-4 {
		t.Errorf("larger: %v, %v, %v", large.v[0], large.v[40*3], large.v[79*3])
	}
}

func TestOrder(t *testing.T) {
	at := func(text string, x, y float64) Line {
		return Line{Text: text, Box: Box{{x, y}, {x + 50, y}, {x + 50, y + 20}, {x, y + 20}}}
	}
	lines := inOrder([]Line{at("4", 100, 63), at("1", 10, 5), at("3", 10, 60), at("2", 100, 0)})
	for i, l := range lines {
		if l.Text != string(rune('1'+i)) {
			t.Fatalf("%d is %q", i, l.Text)
		}
	}
}

func TestText(t *testing.T) {
	if got := clean("เเม่  นํา "); got != "แม่ นำ" {
		t.Errorf("clean: %q", got)
	}
	if a, b := Fold("ลำบาก ที่ Shop"), Fold("ลาบากที shop"); a != b || a != "ลาบากทshop" {
		t.Errorf("fold: %q, %q", a, b)
	}
	for text, want := range map[string]bool{"ก": false, "--": false, "中文": false, "abcd": true, "ab": false} {
		if got := worth(Line{Text: text, Sure: 0.6}); got != want {
			t.Errorf("worth %q: %v", text, got)
		}
	}
	if !worth(Line{Text: "50", Sure: 0.95}) {
		t.Error("a sure number is worth keeping")
	}
	for _, c := range []struct {
		a, b string
		want bool
	}{{"โรงเรียนหมอนทอง", "โรงเรยนหมอนทอง", true}, {"abcd", "abxy", false}, {"", "a", false}, {"สวัสดี", "ลดราคา", false}} {
		if got := agree(c.a, c.b); got != c.want {
			t.Errorf("agree(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestFramesOfAVideo(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("no ffmpeg")
	}
	path := filepath.Join(t.TempDir(), "v.mp4")
	if out, err := exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc=s=1600x900:d=9:r=10", "-pix_fmt", "yuv420p", path).CombinedOutput(); err != nil {
		t.Skipf("no test video: %v %s", err, out)
	}
	f, err := openFrames(t.Context(), ffmpeg, path, 9)
	if err != nil {
		t.Fatal(err)
	}
	var at []float64
	for {
		img, second, err := f.next()
		if err != nil {
			break
		}
		if img.Rect.Dx() != 1280 || img.Rect.Dy() != 720 {
			t.Fatalf("size %v", img.Rect)
		}
		at = append(at, second)
	}
	f.close()
	if len(at) != 5 || at[0] != 0 || math.Abs(at[4]-8) > 0.2 {
		t.Errorf("frames at %v", at)
	}
	sound := filepath.Join(t.TempDir(), "s.wav")
	if exec.Command(ffmpeg, "-v", "error", "-f", "lavfi", "-i", "sine=d=1", sound).Run() == nil {
		if f, err = openFrames(t.Context(), ffmpeg, sound, 1); err != nil {
			t.Fatal(err)
		}
		if _, _, err := f.next(); !errors.Is(err, ErrNoPicture) {
			t.Errorf("sound only: %v", err)
		}
		f.close()
	}
	ctx, cancel := context.WithCancel(t.Context())
	if f, err = openFrames(ctx, ffmpeg, path, 9); err != nil {
		t.Fatal(err)
	}
	cancel()
	for err == nil {
		_, _, err = f.next()
	}
	f.close()
	if !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled: %v", err)
	}
}

// With the real models: nothing in an empty picture, a long picture and a
// tiny one, and the same text in both packs.
func TestRealModels(t *testing.T) {
	e := New(models(t))
	for _, size := range [][2]int{{1, 1}, {8, 8}, {30, 2000}, {2000, 30}, {640, 480}, {4000, 3000}} {
		img := image.NewRGBA(image.Rect(0, 0, size[0], size[1]))
		for i := range img.Pix {
			img.Pix[i] = 255
		}
		img.Set(0, 0, color.Black)
		for _, pack := range []string{ThaiEnglish, Every} {
			lines, _, _, err := e.Read(t.Context(), pack, img)
			if err != nil || len(lines) > 0 {
				t.Errorf("%v %s: %v %v", size, pack, lines, err)
			}
		}
	}
	e.Rest()
}
