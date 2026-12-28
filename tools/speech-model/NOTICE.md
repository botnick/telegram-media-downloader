Models of the built-in speech to text engine. The dashboard downloads them when the engine is switched on; nobody has to do it by hand.

**`poopeyasr-50m-int8.safetensors`** (Thai and English): [Paxa PoopeyASR](https://huggingface.co/paxalabs/paxa-poopeyasr-50m) by [Paxa Labs](https://paxalabs.com), [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/), taken from the [ONNX copy](https://huggingface.co/pythainlp/pythaiasr-paxa-poopeyasr-50m-onnx) of PyThaiNLP. Changed: linear layers stored as int8 with one scale for each output, and packed into one file (`tools/speech-model/pack.py`). This file is under the same licence. Paper: [arXiv:2612.05198](https://arxiv.org/abs/2612.05198).

**`ggml-small-q5_1.bin`** (every other language): [Whisper](https://github.com/openai/whisper) small by OpenAI, in the 5-bit form of [whisper.cpp](https://github.com/ggml-org/whisper.cpp), unchanged. MIT License:

> Copyright (c) 2022 OpenAI
>
> Permission is hereby granted, free of charge, to any person obtaining a copy of this software and associated documentation files (the "Software"), to deal in the Software without restriction, including without limitation the rights to use, copy, modify, merge, publish, distribute, sublicense, and/or sell copies of the Software, and to permit persons to whom the Software is furnished to do so, subject to the following conditions:
>
> The above copyright notice and this permission notice shall be included in all copies or substantial portions of the Software.
>
> THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY, FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM, OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE SOFTWARE.
