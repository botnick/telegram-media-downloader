The model that finds photos and videos by a description of them. The dashboard downloads it when **Search by picture** is switched on; nobody has to do it by hand.

- **`sight-pictures.safetensors`** looks at pictures.
- **`sight-words.safetensors`** reads the description, in about a hundred languages.

Both are parts of [CLIP ViT-B/32 with XLM-RoBERTa base](https://huggingface.co/laion/CLIP-ViT-B-32-xlm-roberta-base-laion5B-s13B-b90k) by [LAION](https://laion.ai), trained on LAION-5B, under the [MIT License](https://opensource.org/license/mit), and so are these files. Changed: the weights are rounded to 8 bits, those of the word table to 4, and packed into one file for each part (`tools/sight-model/pack.py`).
