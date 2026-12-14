#!/usr/bin/env python3
"""Build a local, reviewable Yaji example without executing the work or uploading data."""
import argparse
import base64
import html
import json
from pathlib import Path


def sample(path):
    if path.stat().st_size > 8192:
        raise ValueError("Choose a short, sanitized text sample.")
    text = path.read_text(encoding="utf-8").strip()
    if not 1 <= len(text) <= 800 or "\0" in text:
        raise ValueError("Each example must contain 1–800 characters.")
    return text


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--headline", required=True)
    parser.add_argument("--before", type=Path)
    parser.add_argument("--after", type=Path)
    parser.add_argument("--image", type=Path, help="Approved local image for the preview")
    parser.add_argument(
        "--out", required=True, type=Path, help="A new directory outside the work package"
    )
    a = parser.parse_args()
    data = {"headline": a.headline.strip()}
    if not 1 <= len(data["headline"]) <= 100 or bool(a.before) != bool(a.after):
        parser.error("Use a 1–100 character headline and paired before/after examples.")
    content = "<h1>" + html.escape(data["headline"]) + "</h1>"
    if a.image:
        if a.image.stat().st_size > 5 * 1024 * 1024:
            parser.error("Image exceeds 5 MiB")
        image = a.image.read_bytes()
        formats = {b"\x89PNG\r\n\x1a\n": "png", b"\xff\xd8\xff": "jpeg", b"GIF8": "gif"}
        kind = next((fmt for magic, fmt in formats.items() if image.startswith(magic)), None)
        if not kind:
            parser.error("Expected a PNG, JPEG or GIF image")
        content += f'<img alt="" src="data:image/{kind};base64,{base64.b64encode(image).decode()}">'
    if a.before:
        data.update(before=sample(a.before), after=sample(a.after))
        for key, label in [("before", "输入"), ("after", "结果")]:
            content += f"<section><h2>{label}</h2><p>{html.escape(data[key])}</p></section>"
    a.out.mkdir(mode=0o700)
    (a.out / "creation.json").write_text(
        json.dumps({"showcase": data}, ensure_ascii=False, indent=2), encoding="utf-8"
    )
    (a.out / "review.html").write_text(
        """<!doctype html><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>雅集 · 样例预览</title><style>body{max-width:810px;margin:5vh auto;padding:20px;background:#f5f2e8;color:#183f36;font:16px/1.65 system-ui;overflow-wrap:anywhere}section{margin:20px 0;padding:16px 28px;border-radius:14px;background:white}p{white-space:pre-wrap}h2{font-size:14px}img{max-width:100%;border-radius:12px}</style>"""
        + content,
        encoding="utf-8",
    )


if __name__ == "__main__":
    main()
