Models that read text in pictures and videos. The dashboard downloads them when **Text in pictures** is switched on; nobody has to do it by hand.

**`text-th-en.safetensors`** (Thai and English) holds three models:

- [PP-OCRv6 tiny](https://huggingface.co/PaddlePaddle/PP-OCRv6_tiny_det_onnx), which finds the lines, and [PP-OCRv5 mobile for Thai](https://huggingface.co/PaddlePaddle/th_PP-OCRv5_mobile_rec_onnx), which reads them. Copyright (c) PaddlePaddle Authors.
- The reader for letters without loops of [OpenThai2.2-OCR-Text](https://huggingface.co/iapp/OpenThai2.2-OCR-Text-20261127) by iApp Technology, trained from PP-OCRv6 tiny.

**`text-many.safetensors`** (Chinese, Japanese and languages in Latin letters): [PP-OCRv6 small](https://huggingface.co/PaddlePaddle/PP-OCRv6_small_rec_onnx). Copyright (c) PaddlePaddle Authors.

**`text-scripts.safetensors`** holds seven PP-OCRv5 mobile readers, one each for [Cyrillic](https://huggingface.co/PaddlePaddle/cyrillic_PP-OCRv5_mobile_rec_onnx), [Korean](https://huggingface.co/PaddlePaddle/korean_PP-OCRv5_mobile_rec_onnx), [Arabic](https://huggingface.co/PaddlePaddle/arabic_PP-OCRv5_mobile_rec_onnx), [Devanagari](https://huggingface.co/PaddlePaddle/devanagari_PP-OCRv5_mobile_rec_onnx), [Tamil](https://huggingface.co/PaddlePaddle/ta_PP-OCRv5_mobile_rec_onnx), [Telugu](https://huggingface.co/PaddlePaddle/te_PP-OCRv5_mobile_rec_onnx) and [Greek](https://huggingface.co/PaddlePaddle/el_PP-OCRv5_mobile_rec_onnx) letters. Copyright (c) PaddlePaddle Authors.

All of them are under the [Apache License 2.0](https://www.apache.org/licenses/LICENSE-2.0), and so are these files. Changed: the networks are written down as lists of steps, with normalisation and scales folded into the layers before them, and packed into one file each (`tools/text-model/pack.py`).
