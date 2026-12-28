package graph

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"math/rand/v2"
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
	read, err := neural.ParseTensors(append(append(binary.LittleEndian.AppendUint64(nil, uint64(len(text))), text...), body...))
	if err != nil {
		t.Fatal(err)
	}
	return read
}

// A convolution computed place by place, as it is defined.
func slowly(x *Picture, h, w, out int, weight func(o, ky, kx, c int) float32, bias []float32, size, stride [2]int, pad [4]int) []float32 {
	y := make([]float32, 0, h*w*out)
	for r := range h {
		for k := range w {
			for o := range out {
				sum := bias[o]
				for ky := range size[0] {
					for kx := range size[1] {
						py, px := r*stride[0]-pad[0]+ky, k*stride[1]-pad[1]+kx
						if py < 0 || px < 0 || py >= x.H || px >= x.W {
							continue
						}
						for c := range x.C {
							sum += x.V[(py*x.W+px)*x.C+c] * weight(o, ky, kx, c)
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
	x := &Picture{h, w, c, randoms(h * w * c)}
	weights, bias := randoms(out*3*3*c), randoms(out)
	n, err := New(model(t, `[{"op":"conv","in":[0],"channels":21,"size":[3,3],"stride":[2,1],"pad":[1,1,1,1]}]`,
		map[string][]float32{"n.1.weight": weights, "n.1.bias": bias}, nil), "n", c)
	if err != nil {
		t.Fatal(err)
	}
	got := n.Run(3, &Picture{h, w, c, slices.Clone(x.V)})
	want := slowly(x, 5, 11, out, func(o, ky, kx, i int) float32 { return weights[((o*3+ky)*3+kx)*c+i] }, bias, [2]int{3, 3}, [2]int{2, 1}, [4]int{1, 1, 1, 1})
	compare(t, "conv", got, 5, 11, out, want)

	weights, bias = randoms(5*5*c), randoms(c)
	n, err = New(model(t, `[{"op":"depth","in":[0],"size":[5,5],"stride":[1,2],"pad":[2,2,2,2]}]`,
		map[string][]float32{"n.1.weight": weights, "n.1.bias": bias}, nil), "n", c)
	if err != nil {
		t.Fatal(err)
	}
	got = n.Run(3, &Picture{h, w, c, slices.Clone(x.V)})
	want = slowly(x, 9, 6, c, func(o, ky, kx, i int) float32 {
		if o != i {
			return 0
		}
		return weights[(ky*5+kx)*c+i]
	}, bias, [2]int{5, 5}, [2]int{1, 2}, [4]int{2, 2, 2, 2})
	compare(t, "depth", got, 9, 6, c, want)
}

func compare(t *testing.T, what string, got *Picture, h, w, c int, want []float32) {
	t.Helper()
	if got.H != h || got.W != w || got.C != c {
		t.Fatalf("%s: %dx%dx%d, want %dx%dx%d", what, got.H, got.W, got.C, h, w, c)
	}
	for i := range want {
		if math.Abs(float64(got.V[i]-want[i])) > 1e-4 {
			t.Fatalf("%s: value %d is %v, want %v", what, i, got.V[i], want[i])
		}
	}
}

func TestDamagedNets(t *testing.T) {
	for _, steps := range []string{``, `[]`, `{`, `[{"op":"relu"}]`, `[{"op":"relu","in":[1]}]`, `[{"op":"new","in":[0]}]`, `[{"op":"conv","in":[0]}]`,
		`[{"op":"conv","in":[0],"channels":4,"size":[1,1],"stride":[1,1]}]`, `[{"op":"depth","in":[0],"size":[3,3],"stride":[1,1]}]`,
		`[{"op":"attend","in":[0],"heads":2}]`, `[{"op":"average","in":[0]}]`, `[{"op":"enlarge","in":[0]}]`, `[{"op":"add","in":[0]}]`} {
		if _, err := New(model(t, steps, nil, nil), "n", 3); err == nil {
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

func TestSmallSteps(t *testing.T) {
	n, err := New(model(t, `[{"op":"prelu","in":[0],"out":true},{"op":"pool","in":[1]},{"op":"scale","in":[2],"by":2,"out":true}]`,
		map[string][]float32{"n.1.weight": {0.5, 0}}, nil), "n", 2)
	if err != nil {
		t.Fatal(err)
	}
	in := []float32{
		1, -1, -2, 3, 9, 9,
		-4, -5, -6, -7, 9, 9,
		8, 8, 8, 8, 8, 8, // half a window: left out
	}
	all := n.RunAll(2, &Picture{3, 3, 2, in})
	if len(all) != 2 {
		t.Fatal(len(all))
	}
	compare(t, "prelu", all[0], 3, 3, 2, []float32{1, 0, -1, 3, 9, 9, -2, 0, -3, 0, 9, 9, 8, 8, 8, 8, 8, 8})
	compare(t, "pool", all[1], 1, 1, 2, []float32{2, 6})
}
