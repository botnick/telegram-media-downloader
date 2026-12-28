#!/usr/bin/env python3
"""Packs the model that finds adult pictures for the built-in engine.

    pip install numpy==2.5.5
    python tools/nsfw-model/pack.py

nsfw-image-detection-384 by Marqo, Apache 2.0: a small transformer for
pictures, trained on 220,000 photos, drawings, memes and generated pictures.
The weights of the layers become int8 with a scale for each output; the rest
stays float32. The result is core-service/internal/nsfw/model.safetensors,
always the same bytes; the server is built with it inside.
"""

import hashlib
import json
import pathlib
import struct
import sys
import urllib.request

import numpy as np

SOURCE = "https://huggingface.co/Marqo/nsfw-image-detection-384/resolve/0c26ec22111b83f106d72a55f611ec35962bcb65/model.safetensors"
SHA256 = "6bf2e0f64a1d20169736c2836e3a787b12379fdc08ba87f7d94a7a3d58eeefce"
OUT = pathlib.Path(__file__).parents[2] / "core-service/internal/nsfw/model.safetensors"
ABOUT = {
    "title": "nsfw-image-detection-384",
    "author": "Marqo, https://huggingface.co/Marqo",
    "license": "Apache-2.0, https://www.apache.org/licenses/LICENSE-2.0",
    "changes": "Weights rounded to 8 bits, renamed; packed for telegram-media-downloader.",
}
WIDTH = 192


def read(raw):
    size = struct.unpack("<Q", raw[:8])[0]
    head, body = json.loads(raw[8 : 8 + size]), raw[8 + size :]
    for name, about in head.items():
        if name != "__metadata__":
            if about["dtype"] != "F32":
                sys.exit(f"{name}: {about['dtype']}")
            start, end = about["data_offsets"]
            yield name, np.frombuffer(body[start:end], np.float32).reshape(about["shape"])


def main():
    raw = urllib.request.urlopen(SOURCE).read()
    if (digest := hashlib.sha256(raw).hexdigest()) != SHA256:
        sys.exit(f"not the expected file ({digest})")
    w, out = dict(read(raw)), {}

    def floats(name, value):
        out[name] = ("F32", np.ascontiguousarray(value, np.float32))

    def linear(name, source):
        weight = w[source + ".weight"].reshape(w[source + ".weight"].shape[0], -1)
        scale = np.maximum(np.abs(weight).max(axis=1), 1e-9) / 127
        out[name + ".weight"] = ("I8", np.ascontiguousarray(np.rint(weight / scale[:, None]), np.int8))
        floats(name + ".weight_scale", scale)
        floats(name + ".bias", w[source + ".bias"])

    def norm(name, source):
        floats(name + ".weight", w[source + ".weight"])
        floats(name + ".bias", w[source + ".bias"])

    floats("class", w["cls_token"].reshape(WIDTH))
    floats("places", w["pos_embed"].reshape(-1, WIDTH))
    linear("patches", "patch_embed.proj")
    for i in range(12):
        of, to = f"blocks.{i}.", f"layers.{i}."
        norm(to + "first", of + "norm1")
        norm(to + "second", of + "norm2")
        for name, source in (("qkv", "attn.qkv"), ("out", "attn.proj"), ("wide", "mlp.fc1"), ("back", "mlp.fc2")):
            linear(to + name, of + source)
    norm("last", "norm")
    floats("end.weight", w["head.weight"])
    floats("end.bias", w["head.bias"])

    head, body = {"__metadata__": ABOUT}, bytearray()
    for name in sorted(out):
        kind, value = out[name]
        data = value.tobytes()
        head[name] = {"dtype": kind, "shape": list(value.shape), "data_offsets": [len(body), len(body) + len(data)]}
        body += data + b"\0" * (-len(data) % 4)
    text = json.dumps(head, separators=(",", ":")).encode()
    text += b" " * (-len(text) % 8)
    OUT.write_bytes(struct.pack("<Q", len(text)) + text + bytes(body))
    print(OUT.name, OUT.stat().st_size)


if __name__ == "__main__":
    main()
