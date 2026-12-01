# 第三方数据与许可声明（packageid）

本包内置的中文拼音词典数据来自开源项目 [mozillazg/go-pinyin](https://github.com/mozillazg/go-pinyin)
v0.21.0 的 `pinyin_dict.go`（并通过其上游 [mozillazg/pinyin-data](https://github.com/mozillazg/pinyin-data)
整理）。仓库内 `pinyin_dict.go` 由内部生成脚本处理：每个汉字保留首读音（多音字取词典默认读音）、
去声调、`ü` 统一写作 `v`、丢弃非 ASCII 音素。词典随仓库离线发布，运行时不会联网或下载词表。

生成时使用的原始模块版本：`github.com/mozillazg/go-pinyin v0.21.0`（2026-12-01 从模块缓存读取）。
升级词典必须重新生成 `pinyin_dict.go` 并更新本文件中的版本与来源说明。

## go-pinyin MIT License

The MIT License (MIT)

Copyright (c) 2016 mozillazg

Permission is hereby granted, free of charge, to any person obtaining a copy
of this software and associated documentation files (the "Software"), to deal
in the Software without restriction, including without limitation the rights
to use, copy, modify, merge, publish, distribute, sublicense, and/or sell
copies of the Software, and to permit persons to whom the Software is
furnished to do so, subject to the following conditions:

The above copyright notice and this permission notice shall be included in all
copies or substantial portions of the Software.

THE SOFTWARE IS PROVIDED "AS IS", WITHOUT WARRANTY OF ANY KIND, EXPRESS OR
IMPLIED, INCLUDING BUT NOT LIMITED TO THE WARRANTIES OF MERCHANTABILITY,
FITNESS FOR A PARTICULAR PURPOSE AND NONINFRINGEMENT. IN NO EVENT SHALL THE
AUTHORS OR COPYRIGHT HOLDERS BE LIABLE FOR ANY CLAIM, DAMAGES OR OTHER
LIABILITY, WHETHER IN AN ACTION OF CONTRACT, TORT OR OTHERWISE, ARISING FROM,
OUT OF OR IN CONNECTION WITH THE SOFTWARE OR THE USE OR OTHER DEALINGS IN THE
SOFTWARE.
