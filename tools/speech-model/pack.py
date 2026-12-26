#!/usr/bin/env python3
"""Packs the Thai and English speech model for the built-in engine.

    pip install numpy==2.5.5 onnx==1.24.0
    python tools/speech-model/pack.py OUT_DIR

PoopeyASR by Paxa Labs (https://github.com/paxalabs/paxa-poopeyasr), weights
under CC BY-SA 4.0. The input is the public ONNX copy PyThaiNLP publishes under
the same licence. What changes: each linear layer's weights become one byte
with a scale for each output (largest magnitude / 127, rounded half to even),
as in the publisher's own int8 file; every other number stays float32. The
output is a safetensors file, always the same bytes; core-service/internal/
speech/files.go has its checksum.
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

SOURCE = "https://huggingface.co/pythainlp/pythaiasr-paxa-poopeyasr-50m-onnx/resolve/59dc57be3c56be657fcafa72cbf0951a9038e3cb/"
FILES = {
    "config.json": "78358f5c3641330c906baa889367943c5d7d145d3c88a234f4112a7b24c4ca4b",
    "cut.fp32.onnx": "5de13f6d64a6483872cb107cba45ba9d15ef95c1852b2797618cc69d587b3552",
    "frame_encoder.fp32.onnx": "af5386794ee2522e94861426c4136198d173d1d52fbe29b60cf65460e87cf700",
    "front.fp32.onnx": "555d29d5c69e048fbc3c33ed23375638d245dfec1493da6d5c0edb9926233b28",
    "pos.fp32.onnx": "94ae5f8ba1491bf4c3bea9b5229bf993636f1ed3484e5998e4cdebb6677c1367",
    "syllable_reader.fp32.onnx": "788b7f91cdf54579d23ad321b645c7f5992bd14f6037abdd4d64e15cb84feb89",
}
NAME = "poopeyasr-50m-int8.safetensors"
KEEP = ("cut.", "dur.", "c1.", "c2.", "pos.", "bpos.")
ABOUT = {
    "title": "Paxa PoopeyASR-50M, int8",
    "author": "Paxa Labs, https://huggingface.co/paxalabs/paxa-poopeyasr-50m",
    "license": "CC BY-SA 4.0, https://creativecommons.org/licenses/by-sa/4.0/",
    "changes": "Linear layers as int8 with one scale for each output; packed for telegram-media-downloader.",
}


def fetch(folder):
    for name, digest in FILES.items():
        path = folder / name
        if not path.exists():
            urllib.request.urlretrieve(SOURCE + name, path)
        if hashlib.sha256(path.read_bytes()).hexdigest() != digest:
            sys.exit(f"{path}: not the expected file")


def weights(folder):
    out = {}
    for name in FILES:
        if not name.endswith(".onnx"):
            continue
        graph = onnx.load(folder / name).graph
        values = {t.name: numpy_helper.to_array(t) for t in graph.initializer}
        prefix = "cut." if name.startswith("cut.") else ""
        for key, value in values.items():
            if key.endswith((".weight", ".bias")) or key == "rep":
                out[prefix + key] = value
        # The exporter renamed the weights of linear layers: the bias that is
        # added next still has the layer's name.
        readers = {}
        for node in graph.node:
            for value in node.input:
                readers.setdefault(value, []).append(node)
        for node in graph.node:
            if node.op_type != "MatMul":
                continue
            for value in node.input:
                if value.startswith("onnx::MatMul"):
                    bias = [i for i in readers[node.output[0]][0].input if i.endswith(".bias")]
                    out[prefix + bias[0][: -len("bias")] + "weight"] = values[value].T
    return out


def main():
    folder = pathlib.Path(sys.argv[1])
    folder.mkdir(parents=True, exist_ok=True)
    fetch(folder)
    tensors = {}
    for name, value in weights(folder).items():
        value = np.ascontiguousarray(value, np.float32)
        if name.endswith(".weight") and value.ndim == 2 and not name.startswith(KEEP):
            scale = np.abs(value).max(1) / np.float32(127)
            tensors[name] = np.rint(value / scale[:, None]).astype(np.int8)
            tensors[name + "_scale"] = scale
        else:
            tensors[name] = value
    count = sum(v.size for k, v in tensors.items() if not k.endswith("_scale"))
    if count != 50_531_787:
        sys.exit(f"{count} weights, not all of them")
    chars = json.loads((folder / "config.json").read_text("utf-8"))["chars"]
    head, body = {"__metadata__": {**ABOUT, "chars": json.dumps(chars, ensure_ascii=False)}}, bytearray()
    for name in sorted(tensors, key=lambda k: (tensors[k].dtype != np.float32, k)):
        raw = tensors[name].tobytes()
        kind = "F32" if tensors[name].dtype == np.float32 else "I8"
        head[name] = {"dtype": kind, "shape": list(tensors[name].shape), "data_offsets": [len(body), len(body) + len(raw)]}
        body += raw
    text = json.dumps(head, ensure_ascii=False, separators=(",", ":")).encode()
    text += b" " * (-len(text) % 8)
    result = struct.pack("<Q", len(text)) + text + bytes(body)
    (folder / NAME).write_bytes(result)
    print(len(result), hashlib.sha256(result).hexdigest())


if __name__ == "__main__":
    main()
