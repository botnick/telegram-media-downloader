#!/usr/bin/env python3
"""Packs the models that read text in pictures for the built-in engine.

    pip install numpy==2.5.5 onnx==1.24.0
    python tools/text-model/pack.py OUT_DIR

PP-OCR by PaddlePaddle, Apache-2.0: one model finds the lines, one reads Thai
and English on photos, one reads fifty more languages, seven read
Cyrillic, Korean, Arabic, Devanagari, Tamil, Telugu and Greek letters. OpenThai OCR by iApp,
Apache-2.0: reads Thai print, also in letters without loops. The input is their
public ONNX files. The numbers stay the same float32s; what changes is the form: the graph
becomes a short list of steps core-service/internal/ocr/net.go knows, with
batch normalisation and scales folded into the layer before. The output are
safetensors files, always the same bytes; internal/ocr/files.go has their
checksums.
"""

import hashlib
import json
import pathlib
import struct
import sys
import urllib.request

import numpy as np
import onnx
from onnx import numpy_helper

HUB = "https://huggingface.co/"
SOURCES = {
    "find": ("PaddlePaddle/PP-OCRv6_tiny_det_onnx", "2ba1506c0380b8f0b03dd142459aac66d4421f6c", {"inference.onnx": "193bab7a04fca699a6c82e6abb5b81bdb28177f0abd4062552b04908dafb19f8"}),
    "print": ("iapp/OpenThai2.2-OCR-Text-20261127", "81237a7e44cee9588ca31bea0f0abdf0653adcb1", {"rec2.onnx": "6ec0f96f5ade665fc7eb33a9800ed055bc220870cbf963cf97c4750e64cd27ce", "rec_dict.txt": "259ef2636cec0eeae225ae9fd9a63fa9305285650c22d7ec34fe8a82b24c2f1a"}),
    "photo": ("PaddlePaddle/th_PP-OCRv5_mobile_rec_onnx", "1d4adbbafb1034a2fd6618498575b81ea7b69f69", {"inference.onnx": "27618be66018f8598ac0a526a593f9f1cebf794e7eded93428e8fb016e537f5f", "inference.yml": "f6ba7fefc38ca1ff398ddafa75d67d16e0b3757c4e6c833adffee98a981766c9"}),
    "many": ("PaddlePaddle/PP-OCRv6_small_rec_onnx", "b8f84f0b80c529de40b4fbb3544b84fa7233a513", {"inference.onnx": "5435fd747c9e0efe15a96d0b378d5bd157e9492ed8fd80edf08f30d02fa24634", "inference.yml": "ab078671bb49f06228eadccd34f1bb501e157f7a047095ffb943ba81512c77d1"}),
    "cyrillic": ("PaddlePaddle/cyrillic_PP-OCRv5_mobile_rec_onnx", "2cef88145434beb8afa9dd82d77d799eb1ad7b29", {"inference.onnx": "5371ee1ddaa7983cc62d0818d99e982b6804638c85e4f960d59a574094e172e5", "inference.yml": "5c76cc91fa98410178a09f498db10050d0ec1634a660053d3005ab7be581f501"}),
    "korean": ("PaddlePaddle/korean_PP-OCRv5_mobile_rec_onnx", "5c6f574b8e2230adf4287b33e736d71b9fabd28e", {"inference.onnx": "92f0b7785e64fc9090106a241cf4c1eb97472824558272751b88a2a4476d3a08", "inference.yml": "f757fa1c40e99edcf27e9cce879b93eb2a51fa46f5ef39095689b8c37dd75998"}),
    "arabic": ("PaddlePaddle/arabic_PP-OCRv5_mobile_rec_onnx", "14aaedcd75825982689ecf5cd64ab33ee083215a", {"inference.onnx": "799113ebf267fbe742deb99eb36e8d42c9ddc5291ceacf92add41b4d52a59110", "inference.yml": "21368419e6c016c31db55d316d59e11c128e1913e6e6fe10287084710043d3a6"}),
    "devanagari": ("PaddlePaddle/devanagari_PP-OCRv5_mobile_rec_onnx", "251aec19e36739540d35e2cc943f6aa7503b98e5", {"inference.onnx": "cb789212ce96c69d3e74728ae4309d179281d68cb3945d0616b67cafab41c986", "inference.yml": "9bd172dd26440c8ce94d1cde5d5baea6aefdc7cf3c5c8492e0beedef656d4e54"}),
    "ta": ("PaddlePaddle/ta_PP-OCRv5_mobile_rec_onnx", "0db89798af0d5218fad9ea7ace0557526e9077f1", {"inference.onnx": "c6d2b682d2a0ea4cb1fccdba295976f93fd439964d16cdc666cadef531accbee", "inference.yml": "88a28f5a1bb30cabe38a0985cb5e6619fa4f0c7c78e57a08274674228c5219a6"}),
    "te": ("PaddlePaddle/te_PP-OCRv5_mobile_rec_onnx", "f1197c83430241c58c64b0952b3a80366d04eeba", {"inference.onnx": "8238bfc46d4cffe720ed6706e3842802467343497428693ff2bfb4e6b3caa36b", "inference.yml": "acebbe53f1831bf28ddfed75aedf58225d7aa5d09100c1d5a9140a2a53b137ce"}),
    "el": ("PaddlePaddle/el_PP-OCRv5_mobile_rec_onnx", "8152b89d2ee0e1d4c92decab75fe75e5e3d836b6", {"inference.onnx": "2acf17fcaea2bc81b878e311e6263b8885f48bb03796f75f9f30ed3242bbaa6d", "inference.yml": "17d85b2fe2d2f24cd4ab07bcbc33e0c126859b956ced36e281dc65e2d0c1f0bf"}),
}
SCRIPTS = ("cyrillic", "korean", "arabic", "devanagari", "ta", "te", "el")
PACKS = {"text-th-en.safetensors": ("find", "photo", "print"), "text-many.safetensors": ("many",), "text-scripts.safetensors": SCRIPTS}
ABOUT = {
    "title": "PP-OCR and OpenThai OCR, text detection and recognition",
    "author": "PaddlePaddle Authors, https://huggingface.co/PaddlePaddle; iApp Technology, https://huggingface.co/iapp",
    "license": "Apache-2.0, https://www.apache.org/licenses/LICENSE-2.0",
    "changes": "Rewritten as a list of steps, scales folded into the layers before; packed for telegram-media-downloader.",
}


def fetch(folder, name):
    repo, revision, files = SOURCES[name]
    paths = []
    for file, digest in files.items():
        path = folder / f"{name}-{file}"
        if not path.exists():
            urllib.request.urlretrieve(f"{HUB}{repo}/resolve/{revision}/{file}", path)
        if hashlib.sha256(path.read_bytes()).hexdigest() != digest:
            sys.exit(f"{path}: not the expected file")
        paths.append(path)
    return paths


def characters(path):
    """One in each line, or the character_dict of a yml: the only list of its
    indent."""
    lines = path.read_text("utf-8").split("\n")
    if path.suffix == ".txt":
        return [line for line in lines if line]
    out = []
    for line in lines[lines.index("  character_dict:") + 1 :]:
        if not line.startswith("  - "):
            break
        value = line[4:]
        if value[:1] == "'" and value[-1:] == "'" and len(value) > 1:
            value = value[1:-1].replace("''", "'")
        elif value[:1] == '"':
            value = json.loads(value)
        out.append(value)
    return out


class Lowering:
    """Heights and widths come first here and channels last, so everything
    that only moves axes falls away."""

    def __init__(self, path, prefix):
        self.graph, self.prefix = onnx.load(path).graph, prefix
        self.fixed = {t.name: numpy_helper.to_array(t) for t in self.graph.initializer}
        self.same, self.steps, self.tensors = {}, [], {}
        self.nodes = []
        for node in self.graph.node:
            if node.op_type == "Constant":
                self.fixed[node.output[0]] = numpy_helper.to_array(node.attribute[0].t)
            elif node.op_type == "Identity":
                self.same[node.output[0]] = node.input[0]
            else:
                self.nodes.append(node)
        self.made = {}  # value -> step
        self.done = set()

    def name(self, value):
        while value in self.same:
            value = self.same[value]
        return value

    def const(self, value):
        return self.fixed.get(self.name(value))

    def readers(self, value):
        """The nodes from here on that use a value."""
        value = self.name(value)
        return [n for n in self.nodes[self.at :] if value in map(self.name, n.input)]

    def only(self, value, kind):
        return next((n for n in self.readers(value) if n.op_type == kind), None)

    def step(self, op, inputs, output, **more):
        step = {"op": op, "in": [self.name(i) for i in inputs], "out": output, **more}
        self.steps.append(step)
        self.made[output] = step

    def layer(self, op, value, output, weights, bias, **more):
        self.step(op, [value], output, **more)
        self.made[output].update(weight=np.float64(weights), bias=np.zeros(weights.shape[-1 if op == "depth" else 0]) if bias is None else np.float64(bias))

    def affine(self, value, output, by, plus):
        """x*by + plus, for numbers or one for each channel."""
        by, plus = np.float64(by).ravel(), np.float64(plus).ravel()
        if by.size == 1 and by[0] == 1 and not plus.any():
            self.same[output] = value
            return
        source = self.made.get(self.name(value))
        if source and source["op"] in ("conv", "depth", "deconv", "scale") and len(self.readers(value)) == 1:
            if source["op"] == "scale":
                source["by"], source["plus"] = source["by"] * by, source["plus"] * by + plus
            else:
                shape = {"conv": (-1, 1, 1, 1), "depth": (1, 1, -1), "deconv": (-1, 1)}[source["op"]]
                if source["op"] == "deconv":  # four places for each channel
                    each = np.tile(by if by.size > 1 else np.repeat(by, source["bias"].size // 4), 4)
                    more = np.tile(plus if plus.size > 1 else np.repeat(plus, source["bias"].size // 4), 4)
                    source["weight"], source["bias"] = source["weight"] * each.reshape(shape), source["bias"] * each + more
                else:
                    source["weight"], source["bias"] = source["weight"] * by.reshape(shape), source["bias"] * by + plus
            self.same[output] = value
            return
        if by.size != 1 or plus.size != 1:
            sys.exit(f"{output}: a scale for each channel with no layer before it")
        self.step("scale", [value], output, by=by, plus=plus)

    def curve(self, node, whole, part):
        """x*sigmoid(x) and x*hardsigmoid(x) are one step, a gate is another."""
        value, output = node.input[0], node.output[0]
        times = self.only(output, "Mul")
        if times and self.name(value) in map(self.name, times.input):
            self.done.add(times.output[0])
            self.step(whole, [value], times.output[0])
        else:
            self.step(part[0], [value], output, **part[1])

    def run(self):
        for self.at, node in enumerate(self.nodes):
            if node.output[0] not in self.done:
                self.lower(node)
        end = self.name(self.graph.output[0].name)
        # Plain numbers for the values, which are free to use again after
        # their last reader.
        numbers = {self.name(self.graph.input[0].name): 0}
        out = []
        for step in self.steps:
            numbers[step["out"]] = len(numbers)
            line = {"op": step["op"], "in": [numbers[self.name(i)] for i in step["in"]]}
            for key, value in step.items():
                if key in ("weight", "bias"):
                    name = f"{self.prefix}{numbers[step['out']]}.{key}"
                    self.tensors[name] = np.ascontiguousarray(value, np.float32)
                elif key in ("by", "plus"):
                    line[key] = float(np.float32(value[0]))
                elif key not in ("op", "in", "out"):
                    line[key] = value
            out.append(line)
        if numbers[end] != len(out):
            sys.exit("the last step is not the result")
        return out

    def lower(self, node):
        kind, a = node.op_type, {x.name: onnx.helper.get_attribute_value(x) for x in node.attribute}
        inputs, output = list(node.input), node.output[0]
        fixed = [self.const(i) for i in inputs]
        if all(f is not None for f in fixed):
            if kind != "Reshape":
                return  # shapes of nothing but numbers
            self.fixed[output] = fixed[0]
        elif kind == "Conv":
            weights, bias = fixed[1], fixed[2] if len(fixed) > 2 else None
            stride, pads = list(a["strides"]), list(a.get("pads", [0, 0, 0, 0]))
            if weights.ndim == 3:  # along a line only
                weights, stride, pads = weights[:, :, None], [1, *stride], [0, pads[0], 0, pads[1]] if len(pads) == 2 else [0] * 4
            size = list(weights.shape[2:])
            if a.get("auto_pad") == b"SAME_UPPER":
                pads = [(k - 1) // 2 for k in size] + [k // 2 for k in size]
            more = {"size": size, "stride": stride, "pad": pads}
            if a["group"] == 1:
                self.layer("conv", inputs[0], output, weights.transpose(0, 2, 3, 1), bias, channels=weights.shape[0], **more)
            elif weights.shape[1] == 1:
                self.layer("depth", inputs[0], output, weights[:, 0].transpose(1, 2, 0), bias, channels=weights.shape[0], **more)
            else:
                sys.exit(f"{output}: a convolution in groups")
        elif kind == "ConvTranspose":
            weights = fixed[1]  # in, out, 2, 2
            if weights.shape[2:] != (2, 2) or list(a["strides"]) != [2, 2]:
                sys.exit(f"{output}: only doubling")
            flat = weights.transpose(2, 3, 1, 0).reshape(-1, weights.shape[0])
            self.layer("deconv", inputs[0], output, flat, None, channels=weights.shape[1])
        elif kind == "MatMul" and fixed[1] is not None:
            weights = fixed[1].T
            self.layer("conv", inputs[0], output, weights.reshape(weights.shape[0], 1, 1, -1), None, channels=weights.shape[0], size=[1, 1], stride=[1, 1], pad=[0, 0, 0, 0])
        elif kind == "BatchNormalization":
            scale, shift, mean, spread = (np.float64(f) for f in fixed[1:])
            by = scale / np.sqrt(spread + a["epsilon"])
            self.affine(inputs[0], output, by, shift - mean * by)
        elif kind in ("Mul", "Add") and any(f is not None for f in fixed):
            value, number = (inputs[1], fixed[0]) if fixed[0] is not None else (inputs[0], fixed[1])
            self.affine(value, output, *((number, 0) if kind == "Mul" else (1, number)))
        elif kind == "Div" and self.only(output, "Erf"):
            x = self.only(self.only(output, "Erf").output[0], "Add")
            y = self.only(x.output[0], "Mul")
            z = self.only(y.output[0], "Mul")
            if self.name(inputs[0]) not in map(self.name, y.input) or 0.5 not in (float(c) for c in map(self.const, z.input) if c is not None):
                sys.exit(f"{output}: not a gelu")
            self.done |= {self.only(output, "Erf").output[0], x.output[0], y.output[0], z.output[0]}
            self.step("gelu", inputs[:1], z.output[0])
        elif kind == "HardSigmoid":
            self.curve(node, "hardswish", ("gate", {"by": np.float64([a["alpha"]]), "plus": np.float64([a.get("beta", 0.5)])}))
        elif kind == "Sigmoid":
            self.curve(node, "swish", ("sigmoid", {}))
        elif kind == "HardSwish":
            self.step("hardswish", inputs, output)
        elif kind == "Relu":
            self.step("relu", inputs, output)
        elif kind == "GlobalAveragePool" or kind == "ReduceMean" and list(a["axes"]) == [2, 3]:
            self.step("mean", inputs, output)
        elif kind == "ReduceMean" and list(a["axes"]) == [-1]:
            self.norm(node)
        elif kind == "Add":
            self.step("add", inputs, output)
        elif kind == "Mul":  # the gate is the one made of a mean
            if self.made[self.name(inputs[1])]["op"] != "gate":
                sys.exit(f"{output}: not a gate")
            self.step("times", inputs, output)
        elif kind == "Concat" and a["axis"] == 1:
            self.step("join", inputs, output)
        elif kind == "MaxPool" and list(a["kernel_shape"]) == [2, 2] and list(a["strides"]) == [1, 1]:
            self.step("max", inputs, output)
        elif kind == "AveragePool" and a["kernel_shape"] == a["strides"]:
            self.step("average", inputs, output, size=list(a["strides"]))
        elif kind == "Resize":
            self.step("enlarge", inputs[:1], output, times=int(fixed[2][2]))
        elif kind == "Reshape" and fixed[1] is not None and fixed[1].size == 5:
            self.attention(node, fixed[1])
        elif kind in ("Shape", "Slice") or kind == "Concat" and output not in self.made and a["axis"] == 0:
            pass  # sizes
        elif kind in ("Unsqueeze", "Squeeze", "Transpose", "Reshape", "Cast"):
            self.same[output] = inputs[0]
        elif kind == "Softmax" and not [n for n in self.readers(output) if n.op_type != "Cast"]:
            self.same[output] = inputs[0]  # the reader does it
        else:
            sys.exit(f"{output}: {kind} is not known")

    def norm(self, node):
        value = node.input[0]
        less = self.only(value, "Sub")
        square = self.only(less.output[0], "Pow")
        mean = self.only(square.output[0], "ReduceMean")
        plus = self.only(mean.output[0], "Add")
        root = self.only(plus.output[0], "Sqrt")
        by = self.only(root.output[0], "Div")
        scale = self.only(by.output[0], "Mul")
        shift = self.only(scale.output[0], "Add")
        chain = [less, square, mean, plus, root, by, scale, shift]
        self.done |= {n.output[0] for n in chain}
        numbers = [next(c for c in map(self.constant, n.input) if c is not None) for n in (plus, scale, shift)]
        self.step("norm", [value], shift.output[0], least=float(numbers[0]), weight=numbers[1].ravel(), bias=numbers[2].ravel())

    def constant(self, value):
        """A number that may still go through a Reshape."""
        found = self.const(value)
        if found is None:
            for node in self.nodes:
                if node.output[0] == self.name(value) and node.op_type == "Reshape":
                    return self.const(node.input[0])
        return found

    def attention(self, node, shape):
        todo = [self.only(node.output[0], "Transpose")]
        while True:  # everything up to the Reshape that joins the heads
            at = todo.pop(0)
            if at.output[0] in self.done:
                continue
            self.done.add(at.output[0])
            size = self.const(at.input[1]) if at.op_type == "Reshape" else None
            if size is not None and size.size == 3:
                break
            todo += self.readers(at.output[0])
        self.step("attend", [node.input[0]], at.output[0], heads=int(shape[3]))


def main():
    folder = pathlib.Path(sys.argv[1])
    folder.mkdir(parents=True, exist_ok=True)
    for file, parts in PACKS.items():
        about, tensors = dict(ABOUT), {}
        for part in parts:
            model, *words = fetch(folder, part)
            lowering = Lowering(model, part + ".")
            about[part] = json.dumps(lowering.run(), separators=(",", ":"))
            if words:
                about[part + ".characters"] = json.dumps(characters(words[0]), ensure_ascii=False)
            tensors |= lowering.tensors
        head, body = {"__metadata__": about}, bytearray()
        for name in sorted(tensors):
            raw = tensors[name].tobytes()
            head[name] = {"dtype": "F32", "shape": list(tensors[name].shape), "data_offsets": [len(body), len(body) + len(raw)]}
            body += raw
        text = json.dumps(head, ensure_ascii=False, separators=(",", ":")).encode()
        text += b" " * (-len(text) % 8)
        result = struct.pack("<Q", len(text)) + text + bytes(body)
        (folder / file).write_bytes(result)
        print(file, len(result), hashlib.sha256(result).hexdigest())


if __name__ == "__main__":
    main()
