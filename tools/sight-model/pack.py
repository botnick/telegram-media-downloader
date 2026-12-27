#!/usr/bin/env python3
"""Packs the model that finds pictures by a description for the built-in engine.

    pip install --index-url https://download.pytorch.org/whl/cpu torch==2.16.0
    pip install numpy==2.5.5
    python tools/sight-model/pack.py OUT_DIR

CLIP ViT-B/32 with XLM-RoBERTa base by LAION, MIT, trained on LAION-5B: a
network for pictures and one for sentences in about a hundred languages. The
input is their public checkpoint. The weights of the layers become int8 with a
scale for each output, those of the word table 4 bits with a scale for each
word; the rest stays float32. The output are two safetensors files, always
the same bytes; core-service/internal/sight/files.go has their checksums.
"""

import hashlib
import json
import pathlib
import struct
import sys
import urllib.request

import numpy as np
import torch

HUB = "https://huggingface.co/laion/CLIP-ViT-B-32-xlm-roberta-base-laion5B-s13B-b90k/resolve/506d40eb551f4801a1c27fc20a31c7b8f590deda/"
SOURCES = {
    "open_clip_pytorch_model.bin": "a5412f19cca70db8d434f68361f7254bd322a553455a63dbb709bd6a650cf378",
    "tokenizer.json": "a898ea75433890f6610f4e470b8ebeb0c21dce5c8dd61f892eb09eb5919d2e2c",
}
ABOUT = {
    "title": "CLIP ViT-B/32 xlm-roberta-base, LAION-5B s13B b90k",
    "author": "LAION, https://huggingface.co/laion",
    "license": "MIT, https://opensource.org/license/mit",
    "changes": "Weights rounded to 8 and 4 bits, renamed; packed for telegram-media-downloader.",
}


def fetch(folder, name):
    path = folder / name
    if not path.exists():
        urllib.request.urlretrieve(HUB + name, path)
    digest = hashlib.sha256()
    with path.open("rb") as file:
        while block := file.read(1 << 24):
            digest.update(block)
    if digest.hexdigest() != SOURCES[name]:
        sys.exit(f"{path}: not the expected file ({digest.hexdigest()})")
    return path


class Pack:
    def __init__(self):
        self.tensors = {}

    def floats(self, name, value):
        self.tensors[name] = ("F32", np.ascontiguousarray(value, np.float32))

    def linear(self, name, weight, bias=None):
        """int8, a scale for each output."""
        scale = np.maximum(np.abs(weight).max(axis=1), 1e-9) / 127
        self.tensors[name + ".weight"] = ("I8", np.ascontiguousarray(np.rint(weight / scale[:, None]), np.int8))
        self.floats(name + ".weight_scale", scale)
        if bias is not None:
            self.floats(name + ".bias", bias)

    def norm(self, name, weight, bias):
        self.floats(name + ".weight", weight)
        self.floats(name + ".bias", bias)

    def write(self, path, about):
        head, body = {"__metadata__": about}, bytearray()
        for name in sorted(self.tensors):
            kind, value = self.tensors[name]
            raw = value.tobytes()
            head[name] = {"dtype": kind, "shape": list(value.shape), "data_offsets": [len(body), len(body) + len(raw)]}
            body += raw + b"\0" * (-len(raw) % 4)
        text = json.dumps(head, ensure_ascii=False, separators=(",", ":")).encode()
        text += b" " * (-len(text) % 8)
        path.write_bytes(struct.pack("<Q", len(text)) + text + bytes(body))
        print(path.name, path.stat().st_size, hashlib.sha256(path.read_bytes()).hexdigest())


def nibbles(table):
    """-7 to 7, two in a byte, the first in the low half. The scale is the one
    of a few that loses the least."""
    most = np.maximum(np.abs(table).max(axis=1, keepdims=True), 1e-9)
    best, scales, loss = None, None, None
    for part in (1.0, 0.85, 0.7, 0.55, 0.45, 0.35):
        scale = most * part / 7
        value = np.clip(np.rint(table / scale), -7, 7)
        miss = ((value * scale - table) ** 2).sum(axis=1, keepdims=True)
        if best is None:
            best, scales, loss = value, scale, miss
        else:
            better = miss < loss
            best, scales, loss = np.where(better, value, best), np.where(better, scale, scales), np.minimum(miss, loss)
    value = best.astype(np.int8) & 15
    return (value[:, 0::2] | value[:, 1::2] << 4).astype(np.int8), scales[:, 0]


def main():
    folder = pathlib.Path(sys.argv[1])
    folder.mkdir(parents=True, exist_ok=True)
    weights = torch.load(fetch(folder, "open_clip_pytorch_model.bin"), map_location="cpu", weights_only=True)["state_dict"]
    w = {name.removeprefix("module."): value.numpy() for name, value in weights.items() if value.ndim}

    pictures = Pack()
    v = "visual."
    pictures.floats("class", w[v + "class_embedding"])
    pictures.floats("places", w[v + "positional_embedding"])
    pictures.floats("patches.weight", w[v + "conv1.weight"].reshape(768, -1))
    pictures.floats("end.weight", w[v + "proj"].T)
    pictures.norm("first", w[v + "ln_pre.weight"], w[v + "ln_pre.bias"])
    pictures.norm("last", w[v + "ln_post.weight"], w[v + "ln_post.bias"])
    for i in range(12):
        of, to = f"{v}transformer.resblocks.{i}.", f"layers.{i}."
        pictures.norm(to + "first", w[of + "ln_1.weight"], w[of + "ln_1.bias"])
        pictures.norm(to + "second", w[of + "ln_2.weight"], w[of + "ln_2.bias"])
        for name, source in (("qkv", "attn.in_proj_"), ("out", "attn.out_proj."), ("wide", "mlp.c_fc."), ("back", "mlp.c_proj.")):
            pictures.linear(to + name, w[of + source + "weight"], w[of + source + "bias"])
    pictures.write(folder / "sight-pictures.safetensors", ABOUT)

    words = Pack()
    t = "text.transformer."
    table, scale = nibbles(w[t + "embeddings.word_embeddings.weight"])
    words.tensors["words"] = ("I8", np.ascontiguousarray(table))
    words.floats("words_scale", scale)
    words.floats("places", w[t + "embeddings.position_embeddings.weight"] + w[t + "embeddings.token_type_embeddings.weight"])
    words.norm("first", w[t + "embeddings.LayerNorm.weight"], w[t + "embeddings.LayerNorm.bias"])
    for i in range(12):
        of, to = f"{t}encoder.layer.{i}.", f"layers.{i}."
        words.linear(to + "qkv", *(np.concatenate([w[f"{of}attention.self.{n}.{kind}"] for n in ("query", "key", "value")]) for kind in ("weight", "bias")))
        for name, source in (("out", "attention.output.dense."), ("wide", "intermediate.dense."), ("back", "output.dense.")):
            words.linear(to + name, w[of + source + "weight"], w[of + source + "bias"])
        words.norm(to + "first", w[of + "attention.output.LayerNorm.weight"], w[of + "attention.output.LayerNorm.bias"])
        words.norm(to + "second", w[of + "output.LayerNorm.weight"], w[of + "output.LayerNorm.bias"])
    words.linear("end.0", w["text.proj.0.weight"])
    words.linear("end.1", w["text.proj.2.weight"])
    vocabulary = json.loads(fetch(folder, "tokenizer.json").read_text("utf-8"))["model"]["vocab"]
    if len(vocabulary) != 250002 or any("\n" in piece for piece, _ in vocabulary):
        sys.exit("not the expected vocabulary")
    words.tensors["pieces"] = ("I8", np.frombuffer("\n".join(piece for piece, _ in vocabulary).encode(), np.int8))
    words.floats("pieces_score", np.float32([score for _, score in vocabulary]))
    words.write(folder / "sight-words.safetensors", ABOUT)


if __name__ == "__main__":
    main()
