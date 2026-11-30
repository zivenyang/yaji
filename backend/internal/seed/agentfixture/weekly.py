"""Render only the requested synthetic weekly report, using no dependencies."""
import json
import sys
from pathlib import Path


def render(items):
    lines = ["# 本周进展", ""]
    owner = "待分配"
    for item in items:
        owner = (item.get("owner") or "").strip() or owner
        lines.append(f"- {item['title']}（负责人：{owner}）")
    return "\n".join(lines)


if __name__ == "__main__":
    print(render(json.loads(Path(sys.argv[1]).read_text(encoding="utf-8"))))
