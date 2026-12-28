package neural

import (
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
)

// Tensors is a safetensors file.
type Tensors struct {
	data    []byte
	entries map[string]struct {
		Type    string `json:"dtype"`
		Shape   []int  `json:"shape"`
		Offsets [2]int `json:"data_offsets"`
	}
	About map[string]string
	Err   error
}

func ReadTensors(path string) (*Tensors, error) {
	raw, err := os.ReadFile(path) // #nosec G304 -- a file of the app's own model directory
	if err != nil {
		return nil, err
	}
	return ParseTensors(raw)
}

// ParseTensors reads a file that is in memory, which has to stay there.
func ParseTensors(raw []byte) (*Tensors, error) {
	damaged := errors.New("the model file is damaged")
	if len(raw) < 8 {
		return nil, damaged
	}
	size := binary.LittleEndian.Uint64(raw)
	if size > uint64(len(raw)-8) {
		return nil, damaged
	}
	head, t := map[string]json.RawMessage{}, &Tensors{data: raw[8+size:]}
	if json.Unmarshal(raw[8:8+size], &head) != nil {
		return nil, damaged
	}
	if about, ok := head["__metadata__"]; ok {
		if json.Unmarshal(about, &t.About) != nil {
			return nil, damaged
		}
		delete(head, "__metadata__")
	}
	rest, err := json.Marshal(head)
	if err != nil || json.Unmarshal(rest, &t.entries) != nil {
		return nil, damaged
	}
	return t, nil
}

func (t *Tensors) bytes(name, kind string, size int, shape ...int) []byte {
	entry, ok := t.entries[name]
	want := size
	for _, n := range shape {
		want *= n
	}
	from, to := entry.Offsets[0], entry.Offsets[1]
	if !ok || entry.Type != kind || from < 0 || to > len(t.data) || to-from != want {
		if t.Err == nil {
			t.Err = fmt.Errorf("the model file is damaged: %s", name)
		}
		return make([]byte, want)
	}
	return t.data[from:to]
}

// Has says whether the file has a tensor of that name.
func (t *Tensors) Has(name string) bool { _, ok := t.entries[name]; return ok }

// Shape is the size of a tensor, nil when there is none of that name.
func (t *Tensors) Shape(name string) []int { return t.entries[name].Shape }

// Raw is a tensor of int8 as its bytes, which stay part of the file.
func (t *Tensors) Raw(name string, shape ...int) []byte { return t.bytes(name, "I8", 1, shape...) }

func (t *Tensors) Floats(name string, shape ...int) []float32 {
	raw := t.bytes(name, "F32", 4, shape...)
	out := make([]float32, len(raw)/4)
	for i := range out {
		out[i] = math.Float32frombits(binary.LittleEndian.Uint32(raw[4*i:]))
	}
	return out
}

// Numbers is Floats for a tensor that may be stored as int8 with a scale for
// each part of its first dimension.
func (t *Tensors) Numbers(name string, shape ...int) []float32 {
	if t.entries[name].Type != "I8" {
		return t.Floats(name, shape...)
	}
	raw := t.Raw(name, shape...)
	scales := t.Floats(name+"_scale", shape[0])
	out, part := make([]float32, len(raw)), len(raw)/shape[0]
	for i, v := range raw {
		out[i] = float32(int8(v)) * scales[i/part] // #nosec G115 -- the bits of an int8
	}
	return out
}

func (t *Tensors) Linear(name string, in, out int) Linear {
	l := t.Turn(name, in, out)
	l.Bias = t.Floats(name+".bias", out)
	return l
}

// Turn is a Linear without a bias.
func (t *Tensors) Turn(name string, in, out int) (l Linear) {
	if t.entries[name+".weight"].Type != "I8" {
		l.Matrix = NewMatrix(t.Floats(name+".weight", out, in), in, out)
		return l
	}
	raw := t.bytes(name+".weight", "I8", 1, out, in)
	l.Matrix = NewByteMatrix(in, out, in)
	copy(l.Scales, t.Floats(name+".weight_scale", out))
	for o := range out {
		at := o/Lanes*in*Lanes + o%Lanes
		for i, v := range raw[o*in : (o+1)*in] {
			l.Matrix.Bytes[at+i*Lanes] = int8(v) // #nosec G115 -- the bits of an int8
		}
	}
	return l
}

func (t *Tensors) Norm(name string, d int) Norm {
	return Norm{t.Floats(name+".weight", d), t.Floats(name+".bias", d)}
}
