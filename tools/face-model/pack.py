#!/usr/bin/env python3
"""Packs the models that find faces and tell people apart for the built-in
engine.

    pip install numpy==2.5.5 onnx==1.24.0
    python tools/face-model/pack.py

YuNet by Shiqi Yu, MIT: finds faces and five points on each. SFace by Yaoyao
Zhong, Apache 2.0: turns a face into 128 numbers, close for the same person.
The input are the ONNX files of the OpenCV Zoo. The graph becomes a list of
steps core-service/internal/graph knows, with batch normalisation folded into
the layer before or after; the large weights of SFace become int8 with a scale
for each output, the rest stays float32. The result is
core-service/internal/faces/model.safetensors, always the same bytes; the
server is built with it inside.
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

ZOO = "https://media.githubusercontent.com/media/opencv/opencv_zoo/48b10fa505aeb51fbd127fc60a5c660040e823b7/models/"
SOURCES = {
    "find": ("face_detection_yunet/face_detection_yunet_2023mar.onnx", "8f2383e4dd3cfbb4553ea8718107fc0423210dc964f9f4280604804ed2552fa4"),
    "know": ("face_recognition_sface/face_recognition_sface_2021dec.onnx", "0ba9fbfa01b5270c96627c4ef784da859931e02f04419c829e83484087c34e79"),
}
OUT = pathlib.Path(__file__).parents[2] / "core-service/internal/faces/model.safetensors"
ABOUT = {
    "title": "YuNet 2023mar and SFace 2021dec",
    "author": "Shiqi Yu, https://github.com/ShiqiYu/libfacedetection; Yaoyao Zhong, https://github.com/zhongyy/SFace; OpenCV Zoo",
    "license": "YuNet: MIT, Copyright (c) 2020 Shiqi Yu. SFace: Apache-2.0, https://www.apache.org/licenses/LICENSE-2.0",
    "changes": "Rewritten as a list of steps, normalisation folded into the layers, large weights of SFace rounded to 8 bits; packed for telegram-media-downloader.",
}
SMALL = 16  # fewer channels than this cannot be a depthwise layer in the engine


class Net:
    def __init__(self, raw, prefix):
        self.graph, self.prefix = onnx.load_from_string(raw).graph, prefix
        self.fixed = {t.name: numpy_helper.to_array(t) for t in self.graph.initializer}
        self.steps, self.made, self.same = [], {}, {}
        self.wait = {}  # value -> scale and shift for the layer that reads it

    def name(self, value):
        while value in self.same:
            value = self.same[value]
        return value

    def step(self, op, inputs, output, **more):
        self.steps.append({"op": op, "from": [self.name(i) for i in inputs], "to": output, **more})
        self.made[output] = self.steps[-1]

    def lower(self):
        for node in self.graph.node:
            kind, a = node.op_type, {x.name: onnx.helper.get_attribute_value(x) for x in node.attribute}
            value, output = node.input[0], node.output[0]
            rest = [self.fixed.get(i) for i in node.input[1:]]
            if kind == "Conv":
                weights, bias = np.float64(rest[0]), rest[1] if len(rest) > 1 else None
                bias = np.zeros(len(weights)) if bias is None else np.float64(bias)
                more = {"size": list(weights.shape[2:]), "stride": list(a["strides"]), "pad": list(a["pads"])}
                if a["group"] == 1:
                    self.step("conv", [value], output, weight=weights.transpose(0, 2, 3, 1), bias=bias, channels=len(weights), **more)
                elif len(weights) >= SMALL:
                    self.step("depth", [value], output, weight=weights[:, 0].transpose(1, 2, 0), bias=bias, channels=len(weights), **more)
                else:
                    full = np.zeros((*weights.shape[:1], *weights.shape[2:], len(weights)))
                    for c in range(len(weights)):
                        full[c, :, :, c] = weights[c, 0]
                    self.step("conv", [value], output, weight=full, bias=bias, channels=len(weights), **more)
            elif kind == "Gemm":  # of a flat 7x7 picture
                by, plus = self.wait.pop(self.name(value))
                weights = np.float64(rest[0]).reshape(128, 1024, 7, 7).transpose(0, 2, 3, 1)
                bias = np.float64(rest[1]) + (weights * plus).sum(axis=(1, 2, 3))
                self.step("conv", [value], output, weight=weights * by, bias=bias, channels=128, size=[7, 7], stride=[1, 1], pad=[0] * 4)
            elif kind == "BatchNormalization":
                scale, shift, mean, spread = (np.float64(r) for r in rest)
                by = scale / np.sqrt(spread + a["epsilon"])
                plus = shift - mean * by
                source = self.made[self.name(value)]
                if source["op"] in ("conv", "depth"):
                    shape = (-1, 1, 1, 1) if source["op"] == "conv" else (1, 1, -1)
                    source["weight"], source["bias"] = source["weight"] * by.reshape(shape), source["bias"] * by + plus
                else:
                    self.wait[self.name(value)] = by, plus
                self.same[output] = value
            elif kind in ("Sub", "Mul") and rest[0] is not None and rest[0].size == 1:
                number = float(rest[0].ravel()[0])
                self.step("scale", [value], output, by=1.0 if kind == "Sub" else number, plus=-number if kind == "Sub" else 0.0)
            elif kind == "PRelu":
                self.step("prelu", [value], output, weight=np.float64(rest[0]).ravel())
            elif kind == "Relu":
                self.step("relu", [value], output)
            elif kind == "Add":
                self.step("add", node.input, output)
            elif kind == "MaxPool" and list(a["kernel_shape"]) == [2, 2] == list(a["strides"]):
                self.step("pool", [value], output)
            elif kind == "Resize" and list(rest[-1][2:]) == [2, 2]:
                self.step("enlarge", [value], output, times=2)
            elif kind in ("Dropout", "Flatten", "Transpose", "Reshape", "Sigmoid"):
                self.same[output] = value  # the engine does what is left of it
            else:
                sys.exit(f"{output}: {kind} is not known")
        if self.wait:
            sys.exit("a normalisation is left over")

    def write(self, tensors, small):
        numbers, lines = {self.graph.input[0].name: 0}, []
        for step in self.steps:
            numbers[step["to"]] = len(numbers)
            line = {"op": step["op"], "in": [numbers[i] for i in step["from"]]}
            name = f"{self.prefix}.{numbers[step['to']]}"
            for key, value in step.items():
                if key == "weight" and small and value.ndim == 4 and value.size > 4096:
                    scale = np.maximum(np.abs(value).max(axis=(1, 2, 3)), 1e-12) / 127
                    tensors[name + ".weight"] = ("I8", np.ascontiguousarray(np.rint(value / scale[:, None, None, None]), np.int8))
                    tensors[name + ".weight_scale"] = ("F32", np.ascontiguousarray(scale, np.float32))
                elif key in ("weight", "bias"):
                    tensors[f"{name}.{key}"] = ("F32", np.ascontiguousarray(value, np.float32))
                elif key not in ("op", "from", "to"):
                    line[key] = value
            lines.append(line)
        return lines


def main():
    about, tensors = dict(ABOUT), {}
    for name, (file, digest) in SOURCES.items():
        raw = urllib.request.urlopen(ZOO + file).read()
        if hashlib.sha256(raw).hexdigest() != digest:
            sys.exit(f"{file}: not the expected file")
        net = Net(raw, name)
        net.lower()
        if name == "find":  # what it says about each place, side by side: face, thing, box, points
            for size in (8, 16, 32):
                net.step("join", [f"{what}_{size}" for what in ("cls", "obj", "bbox", "kps")], f"all_{size}", out=True)
        about[name] = json.dumps(net.write(tensors, name == "know"), separators=(",", ":"))
    head, body = {"__metadata__": about}, bytearray()
    for name in sorted(tensors):
        kind, value = tensors[name]
        raw = value.tobytes()
        head[name] = {"dtype": kind, "shape": list(value.shape), "data_offsets": [len(body), len(body) + len(raw)]}
        body += raw + b"\0" * (-len(raw) % 4)
    text = json.dumps(head, separators=(",", ":")).encode()
    text += b" " * (-len(text) % 8)
    OUT.parent.mkdir(exist_ok=True)
    OUT.write_bytes(struct.pack("<Q", len(text)) + text + bytes(body))
    print(OUT.name, OUT.stat().st_size)


if __name__ == "__main__":
    main()
