#!/usr/bin/env python3
"""Prepare a local Yaji showcase from explicitly selected material. No network or upload."""

import argparse
import base64
import hashlib
import html
import json
from pathlib import Path, PurePosixPath


COVERS = (
    "atlas",
    "city",
    "connector",
    "files",
    "letters",
    "mapkit",
    "notes",
    "ridge",
    "spectrum",
    "tide",
    "title",
)
KINDS = ("site", "doc", "prompt", "skill", "mcp", "plugin", "bundle")


def sample(path):
    if path.stat().st_size > 8192:
        raise ValueError("Choose a short, sanitized text sample.")
    text = path.read_text(encoding="utf-8").strip()
    if not 1 <= len(text) <= 800 or "\0" in text:
        raise ValueError("Each example must contain 1–800 characters.")
    return text


def image_info(data):
    """Read pixel bounds for early feedback. The server performs final validation."""
    if data.startswith(b"\x89PNG\r\n\x1a\n") and data[12:16] == b"IHDR":
        return "png", int.from_bytes(data[16:20], "big"), int.from_bytes(data[20:24], "big")
    if data[:6] in (b"GIF87a", b"GIF89a"):
        return "gif", int.from_bytes(data[6:8], "little"), int.from_bytes(data[8:10], "little")
    if data.startswith(b"\xff\xd8"):
        pos = 2
        while pos + 4 <= len(data) and data[pos] == 255:
            marker = data[pos + 1]
            if marker == 255:
                pos += 1
                continue
            size = int.from_bytes(data[pos + 2 : pos + 4], "big")
            if marker in (0xDA, 0xD9) or size < 2 or pos + size + 2 > len(data):
                break
            if marker in (0xC0, 0xC1, 0xC2) and size >= 8:
                return (
                    "jpeg",
                    int.from_bytes(data[pos + 7 : pos + 9], "big"),
                    int.from_bytes(data[pos + 5 : pos + 7], "big"),
                )
            pos += size + 2
    raise ValueError("Expected a PNG, JPEG or GIF image.")


def review(title, kind, data, cover, src):
    # Only trusted drawing code enters the script. All user text is HTML-escaped
    # and read from the DOM. The preview stays usable directly from file://.
    artwork = Path(__file__).with_name("cover-art.mjs").read_text(encoding="utf-8")
    headline = html.escape(data["headline"])
    caption = html.escape(title)
    samples = "".join(
        f'<h2>{index} · {html.escape(item["label"])}</h2><div class="row">'
        f'<section><b>输入</b><p>{html.escape(item["before"])}</p></section>'
        f'<section><b>结果</b><p>{html.escape(item["after"])}</p></section></div>'
        for index, item in enumerate(data.get("examples", []), 1)
    )
    return f"""<!doctype html><html lang="zh-CN"><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src 'unsafe-inline'; img-src data:; script-src 'unsafe-inline'">
<title>雅集 · 展示预览</title><style>
*{{box-sizing:border-box}}body{{max-width:980px;margin:4vh auto;padding:20px;background:#0c0d0f;color:#fcfaf4;font:15px/1.6 system-ui;overflow-wrap:anywhere}}
h1{{font-size:24px;margin:0}}h2{{font-size:18px;margin:1.5rem 0 0}}p{{white-space:pre-wrap;margin:6px 0}}small,figcaption{{color:#b0b6ba}}figure{{margin:0}}figcaption{{margin:16px 0 6px}}
.row{{display:grid;grid-template-columns:2fr 3fr;gap:20px}}section{{margin-top:20px;padding:18px 24px;border-radius:16px;background:#1b1c20}}
.art{{aspect-ratio:1.72;position:relative;overflow:hidden;isolation:isolate;border-radius:18px;background:linear-gradient(transparent 42%,#05080edb);display:flex;flex-direction:column;justify-content:end;padding:5%}}
.art img{{position:absolute;inset:0;z-index:-1;width:100%;height:100%;object-fit:cover}}.art::before{{content:'';position:absolute;inset:0;background:inherit;z-index:-1}}.art img{{z-index:-2}}
.hero{{aspect-ratio:2.35;justify-content:center;background:linear-gradient(95deg,#060a0d,transparent 70%)}}.hero b{{font-size:clamp(21px,4vw,40px)}}.hero span{{max-width:55%}}.share{{aspect-ratio:1.5;padding-bottom:14%;font-size:clamp(16px,2.5vw,25px)}}.share small{{font-size:14px}}
@media(max-width:600px){{.row{{grid-template-columns:1fr;gap:0}}.hero{{aspect-ratio:1.5}}}}
</style><body><h1>雅集 · 展示预览</h1><small>本地草稿，核对主体、文字遮挡和样例中的敏感信息。</small>
<figure><figcaption>宽屏主图</figcaption><div class="art hero"><b id="title">{caption}</b><span>{headline}</span></div></figure>
<div class="row"><figure><figcaption>发现页</figcaption><div class="art"><b>{caption}</b></div></figure>
<figure><figcaption>分享卡片</figcaption><div class="art share"><b>{headline}</b><small>雅集</small></div></figure></div>
{samples}<p id="error" role="alert"></p>
<script type="module">
{artwork}
const url = '{src}' || 'data:image/svg+xml;charset=utf-8,' + encodeURIComponent(coverArt('{cover}', document.getElementById('title').textContent, '{kind}'))
for (const slot of document.querySelectorAll('.art')) {{
  const img = new Image()
  img.onerror = () => document.getElementById('error').textContent = '图片无法显示，请检查文件。'
  img.src = url
  slot.prepend(img)
}}
</script></body></html>"""


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--title", help="Final work title, used as the illustration seed")
    parser.add_argument("--kind", choices=KINDS, default="")
    parser.add_argument("--headline", required=True)
    parser.add_argument(
        "--example",
        action="append",
        nargs=3,
        metavar=("LABEL", "INPUT", "OUTPUT"),
        default=[],
        help="A short label and two sanitized text files. Repeat up to four times.",
    )
    choice = parser.add_mutually_exclusive_group()
    choice.add_argument("--cover", choices=COVERS, help="Illustration template")
    choice.add_argument("--image", type=Path, help="Approved local image for the preview")
    parser.add_argument("--path", help="Relative image path inside the package, only with --image")
    parser.add_argument(
        "--out", required=True, type=Path, help="A new directory outside the work package"
    )
    a = parser.parse_args()
    data = {"headline": a.headline.strip()}
    title = (a.title if a.title is not None else a.headline).strip()
    if not 1 <= len(data["headline"]) <= 100 or len(a.example) > 4:
        parser.error("Use a 1–100 character headline and up to four examples.")
    if not title or (a.title is not None and len(title) > 80) or "\0" in title + data["headline"]:
        parser.error("Use a 1–80 character work title.")
    if a.path is not None and (
        not a.image
        or not a.path
        or "\\" in a.path
        or ":" in a.path
        or PurePosixPath(a.path).is_absolute()
        or any(part in ("", ".", "..") for part in a.path.split("/"))
    ):
        parser.error("Use a package-relative path with --image.")
    if a.out.exists():
        parser.error("Choose a new output directory.")
    src = ""
    cover = a.cover or "title"
    plan = {"cover": cover}
    try:
        seen = set()
        for label, before, after in a.example:
            label = label.strip()
            if not 1 <= len(label) <= 24:
                parser.error("Choose a label with 1–24 characters.")
            pair = sample(Path(before)), sample(Path(after))
            if pair in seen:
                parser.error("Provide distinct examples.")
            seen.add(pair)
            data.setdefault("examples", []).append(
                {"label": label, "before": pair[0], "after": pair[1]}
            )
        if a.image:
            with a.image.open("rb") as f:
                image = f.read(5 * 1024 * 1024 + 1)
            if len(image) > 5 * 1024 * 1024:
                parser.error("Image exceeds 5 MiB.")
            fmt, width, height = image_info(image)
            if not (128 <= width <= 4096 and 80 <= height <= 4096):
                parser.error("Image must be between 128×80 and 4096×4096.")
            src = f"data:image/{fmt};base64,{base64.b64encode(image).decode()}"
            plan = (
                {"path": a.path, "sha256": "sha256:" + hashlib.sha256(image).hexdigest()}
                if a.path
                else None
            )
        preview = review(title, a.kind, data, cover, src)
    except (ValueError, OSError) as error:
        parser.error(str(error))
    a.out.mkdir(mode=0o700)
    for name, payload in [("creation", {"showcase": data}), ("cover", plan)]:
        if payload:
            (a.out / f"{name}.json").write_text(
                json.dumps(payload, ensure_ascii=False, indent=2), encoding="utf-8"
            )
    (a.out / "review.html").write_text(preview, encoding="utf-8")


if __name__ == "__main__":
    main()
