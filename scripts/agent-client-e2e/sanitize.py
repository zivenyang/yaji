#!/usr/bin/env python3
"""把真实客户端（Claude Code / Codex CLI）原始转录脱敏成证据。

输入：raw.jsonl（claude -p --output-format stream-json 或 codex exec --json）
输出（--out-dir）：
  transcript.sanitized.jsonl  逐事件脱敏转录
  commands.log                Bash 命令与 MCP 工具调用摘要
  agent-final.md              客户端最终回复（脱敏）
  tool-calls.json             工具调用统计与 MCP 工具清单
  sanitize-report.json        脱敏命中计数与文件大小

脱敏范围：Authorization/Bearer、access/refresh/id_token、Cookie、
X-Yaji-Transfer-Token、OAuth code/state 等一次性凭据。不读取客户端凭据存储。
"""

import argparse
import json
import os
import re

MAX_TEXT = 8000

REDACTIONS = [
    # 限用途 PUT 凭据（JSON 字段、curl 头、普通 key: value）
    (re.compile(r'(?i)(X-Yaji-Transfer-Token["\']?\s*[:=]\s*["\']?)([A-Za-z0-9._~+/=-]{6,})'), r"\1<redacted>"),
    # Bearer
    (re.compile(r'(?i)(authorization["\']?\s*[:=]\s*["\']?bearer\s+)([A-Za-z0-9._~+/=-]{8,})'), r"\1<redacted>"),
    # OAuth 令牌字段
    (re.compile(r'(?i)("(?:access|refresh|id)_token"\s*:\s*")([^"]+)'), r"\1<redacted>"),
    (re.compile(r'(?i)("client_secret"\s*:\s*")([^"]+)'), r"\1<redacted>"),
    # Cookie 头
    (re.compile(r'(?i)(cookie["\']?\s*:\s*)([^\r\n"\']+)'), r"\1<redacted>"),
    # OAuth 授权码 / PKCE / state（URL 查询参数）
    (re.compile(r'([?&](?:code|code_verifier|state|access_token|refresh_token|id_token)=)[^&\s"\'<>]+'), r"\1<redacted>"),
    # 登录密码不回显（防御性）
    (re.compile(r'(?i)(password["\']?\s*[:=]\s*["\']?)([^\s"\']{4,})'), r"\1<redacted>"),
]

SECRET_HINTS = ("X-Yaji-Transfer-Token", "authorization", "access_token", "refresh_token", "cookie")


REDACTION_COUNT = [0]


def redact(text: str) -> str:
    out = text
    for pattern, repl in REDACTIONS:
        out = pattern.sub(repl, out)
    if out != text:
        REDACTION_COUNT[0] += 1
    return out


def truncate(text: str, limit: int = MAX_TEXT) -> str:
    if len(text) <= limit:
        return text
    return text[:limit] + f"\n…<truncated {len(text) - limit} chars>"


def sanitize_value(value, hits):
    if isinstance(value, str):
        before = value
        out = redact(value)
        if out != before:
            hits[0] += 1
        return out
    if isinstance(value, list):
        return [sanitize_value(v, hits) for v in value]
    if isinstance(value, dict):
        return {k: sanitize_value(v, hits) for k, v in value.items()}
    return value


def cc_tool_result_text(content) -> str:
    if isinstance(content, str):
        return content
    if isinstance(content, list):
        parts = []
        for item in content:
            if isinstance(item, dict) and item.get("type") == "text":
                parts.append(item.get("text", ""))
            elif isinstance(item, str):
                parts.append(item)
        return "\n".join(parts)
    return json.dumps(content, ensure_ascii=False)


def sanitize_cc(lines, out_dir, hits):
    calls = []
    final_text = ""
    seq = 0
    records = []
    for raw_line in lines:
        raw_line = raw_line.strip()
        if not raw_line:
            continue
        try:
            event = json.loads(raw_line)
        except json.JSONDecodeError:
            continue
        seq += 1
        etype = event.get("type")
        if etype == "system" and event.get("subtype") == "init":
            mcp_servers = [
                {"name": s.get("name"), "status": s.get("status")}
                for s in event.get("mcp_servers", []) or []
            ]
            rec = {
                "evidenceType": "cc_event", "seq": seq, "type": "system", "subtype": "init",
                "cwd": event.get("cwd"), "model": event.get("model"),
                "permissionMode": event.get("permissionMode"),
                "mcpServers": mcp_servers,
                "mcpTools": sorted(t for t in event.get("tools", []) or [] if t.startswith("mcp__")),
                "toolCount": len(event.get("tools", []) or []),
            }
            records.append(rec)
            continue
        if etype == "assistant":
            blocks = []
            for block in event.get("message", {}).get("content", []) or []:
                btype = block.get("type")
                if btype == "text":
                    blocks.append({"kind": "text", "text": truncate(redact(block.get("text", "")))})
                elif btype == "tool_use":
                    name = block.get("name", "")
                    payload = sanitize_value(block.get("input", {}), hits)
                    blocks.append({"kind": "tool_use", "id": block.get("id"), "name": name, "input": payload})
                    calls.append({"name": name, "input": payload})
                elif btype == "thinking":
                    blocks.append({"kind": "thinking", "text": truncate(redact(block.get("thinking", "")))})
            records.append({"evidenceType": "cc_event", "seq": seq, "type": "assistant", "blocks": blocks})
            continue
        if etype == "user":
            results = []
            for block in event.get("message", {}).get("content", []) or []:
                if block.get("type") == "tool_result":
                    text = truncate(redact(cc_tool_result_text(block.get("content"))))
                    results.append({
                        "toolUseId": block.get("tool_use_id"),
                        "isError": bool(block.get("is_error")),
                        "text": text,
                    })
            records.append({"evidenceType": "cc_event", "seq": seq, "type": "user", "toolResults": results})
            continue
        if etype == "result":
            final_text = redact(str(event.get("result", "")))
            records.append({
                "evidenceType": "cc_event", "seq": seq, "type": "result",
                "subtype": event.get("subtype"), "isError": bool(event.get("is_error")),
                "numTurns": event.get("num_turns"), "durationMs": event.get("duration_ms"),
                "result": truncate(final_text),
            })
            continue
        records.append({"evidenceType": "cc_event", "seq": seq, "type": etype})
    return records, calls, final_text


def codex_item_text(item) -> dict:
    itype = item.get("type")
    if itype == "mcp_tool_call":
        result = item.get("result") or {}
        text = ""
        if isinstance(result, dict):
            content = result.get("content") or []
            if isinstance(content, list):
                text = "\n".join(c.get("text", "") for c in content if isinstance(c, dict))
            if not text and result.get("structured_content") is not None:
                text = json.dumps(result.get("structured_content"), ensure_ascii=False)
        return {
            "kind": "mcp_tool_call", "server": item.get("server"), "tool": item.get("tool"),
            "arguments": item.get("arguments"), "status": item.get("status"),
            "error": item.get("error"), "resultText": truncate(redact(text)),
        }
    if itype == "command_execution":
        return {
            "kind": "command", "command": truncate(redact(item.get("command", ""))),
            "exitCode": item.get("exit_code"), "status": item.get("status"),
            "output": truncate(redact(item.get("aggregated_output", ""))),
        }
    if itype == "agent_message":
        return {"kind": "agent_message", "text": truncate(redact(item.get("text", "")))}
    if itype == "file_change":
        return {"kind": "file_change", "changes": item.get("changes")}
    if itype == "error":
        return {"kind": "error", "message": truncate(redact(item.get("message", "")))}
    return {"kind": itype}


def sanitize_codex(lines, out_dir, hits):
    calls = []
    final_text = ""
    seq = 0
    records = []
    for raw_line in lines:
        raw_line = raw_line.strip()
        if not raw_line:
            continue
        try:
            event = json.loads(raw_line)
        except json.JSONDecodeError:
            continue
        seq += 1
        etype = event.get("type")
        item = event.get("item")
        if item and etype in ("item.started", "item.completed"):
            cleaned = codex_item_text(item)
            cleaned = sanitize_value(cleaned, hits)
            if cleaned.get("kind") == "mcp_tool_call" and etype == "item.completed":
                calls.append({
                    "name": "mcp:" + str(cleaned.get("server")) + ":" + str(cleaned.get("tool")),
                    "input": cleaned.get("arguments"),
                })
            if cleaned.get("kind") == "command" and etype == "item.started":
                calls.append({"name": "Bash", "input": {"command": cleaned.get("command")}})
            if cleaned.get("kind") == "agent_message":
                final_text = cleaned.get("text", "") or final_text
            records.append({"evidenceType": "codex_event", "seq": seq, "type": etype, "item": cleaned})
            continue
        if etype == "turn.completed":
            records.append({"evidenceType": "codex_event", "seq": seq, "type": etype, "usage": event.get("usage")})
            continue
        records.append({"evidenceType": "codex_event", "seq": seq, "type": etype})
    return records, calls, final_text


def write_commands_log(path, calls, hits):
    lines = []
    mcp_count = 0
    bash_count = 0
    for idx, call in enumerate(calls, 1):
        name = call.get("name") or ""
        payload = json.dumps(sanitize_value(call.get("input"), hits), ensure_ascii=False)
        payload = truncate(payload, 1200)
        if name.startswith("mcp__") or name.startswith("mcp:"):
            mcp_count += 1
            label = name[len("mcp__"):] if name.startswith("mcp__") else name[4:]
            label = label.replace("yaji__", "", 1) if label.startswith("yaji__") else label
            lines.append(f"[{idx:03d}] MCP {label} args={payload}")
        elif name in ("ToolSearch", "Write", "Read", "Edit", "Glob", "Grep", "WebFetch", "WebSearch", "Task"):
            lines.append(f"[{idx:03d}] TOOL {name} args={payload}")
        else:
            bash_count += 1
            command = payload
            if isinstance(call.get("input"), dict) and call["input"].get("command"):
                command = truncate(redact(str(call["input"]["command"])), 1200)
            lines.append(f"[{idx:03d}] BASH {name or 'Bash'} command={command}")
    with open(path, "w", encoding="utf-8") as fh:
        fh.write("\n".join(lines) + "\n")
    return mcp_count, bash_count


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--client", required=True, choices=["cc", "codex"])
    ap.add_argument("--raw", required=True)
    ap.add_argument("--out-dir", required=True)
    args = ap.parse_args()

    os.makedirs(args.out_dir, exist_ok=True)
    hits = [0]
    with open(args.raw, "r", encoding="utf-8", errors="replace") as fh:
        lines = fh.readlines()
    if args.client == "cc":
        records, calls, final_text = sanitize_cc(lines, args.out_dir, hits)
    else:
        records, calls, final_text = sanitize_codex(lines, args.out_dir, hits)

    transcript_path = os.path.join(args.out_dir, "transcript.sanitized.jsonl")
    with open(transcript_path, "w", encoding="utf-8") as fh:
        for rec in records:
            fh.write(json.dumps(rec, ensure_ascii=False) + "\n")

    commands_path = os.path.join(args.out_dir, "commands.log")
    mcp_count, bash_count = write_commands_log(commands_path, calls, hits)

    final_path = os.path.join(args.out_dir, "agent-final.md")
    with open(final_path, "w", encoding="utf-8") as fh:
        fh.write(final_text or "（客户端未输出最终消息）\n")

    mcp_tools = sorted({c["name"] for c in calls if c.get("name", "").startswith("mcp:")})
    tool_calls = {
        "mcpCallCount": mcp_count,
        "bashCallCount": bash_count,
        "mcpToolsCalled": [t[4:] for t in mcp_tools],
        "toolCallTotal": len(calls),
    }
    with open(os.path.join(args.out_dir, "tool-calls.json"), "w", encoding="utf-8") as fh:
        json.dump(tool_calls, fh, ensure_ascii=False, indent=2)
        fh.write("\n")

    report = {
        "client": args.client,
        "rawLines": len(lines),
        "transcriptRecords": len(records),
        "redactionHits": REDACTION_COUNT[0],
        "transcriptBytes": os.path.getsize(transcript_path),
        "commandsLogBytes": os.path.getsize(commands_path),
        "mcpCalls": mcp_count,
        "bashCalls": bash_count,
        "finalAnswerBytes": len(final_text),
    }
    with open(os.path.join(args.out_dir, "sanitize-report.json"), "w", encoding="utf-8") as fh:
        json.dump(report, fh, ensure_ascii=False, indent=2)
        fh.write("\n")
    print(json.dumps(report, ensure_ascii=False))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
