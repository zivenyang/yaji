"""Exercise the installed Bingdi backend against a disposable Yaji instance.

The caller selects the backend checkout via PYTHONPATH and its virtualenv.
No model, saved bindings, persistent cases or installed skills are needed.
"""

import asyncio
import base64
import hashlib
import html
import json
import os
import re
import secrets
from http.cookiejar import MozillaCookieJar
import sys
from urllib.parse import parse_qs, urlsplit

import httpx


CASES = {
    "补充本周负责人": ("public", "请在周报正文单独写明负责人为小夏。", "小夏"),
    "注明设备风险": ("internal", "请在正文写明旧设备缺货风险。", "旧设备缺货"),
}


async def connect(http, origin, scopes):
    """Ordinary registration and consent. Keep this test account in memory only."""
    from app.services.yaji_gateway import COMMUNITY_TOOLS, READ_TOOLS, YajiClient

    jar = MozillaCookieJar(os.environ["YAJI_SMOKE_OTHER_SESSION_FILE"])
    jar.load(ignore_discard=True)
    http.cookies.update(httpx.Cookies(jar))
    expected = (await http.get("/api/auth/session")).json()["user"]["id"]
    callback = "http://127.0.0.1:53682/bingdi-cycle"
    client_id = (
        (
            await http.post(
                "/oauth/register",
                json={
                    "client_name": "Bingdi local acceptance",
                    "redirect_uris": [callback],
                    "token_endpoint_auth_method": "none",
                    "scope": " ".join(scopes),
                },
            )
        )
        .raise_for_status()
        .json()["client_id"]
    )
    verifier, state = secrets.token_urlsafe(48), secrets.token_urlsafe(24)
    challenge = (
        base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    )
    page = await http.get(
        "/oauth/authorize",
        params={
            "response_type": "code",
            "client_id": client_id,
            "redirect_uri": callback,
            "state": state,
            "scope": " ".join(scopes),
            "resource": origin + "/mcp",
            "code_challenge_method": "S256",
            "code_challenge": challenge,
        },
    )
    token = html.unescape(
        re.search(r'name="state_token" value="([^"]+)"', page.raise_for_status().text)[1]
    )
    consent = await http.post(
        "/oauth/authorize",
        data={
            "state_token": token,
            "decision": "approve",
        },
    )
    location = consent.headers["location"]
    assert location.partition("?")[0] == callback
    result = parse_qs(urlsplit(location).query)
    assert result["state"] == [state]
    grant = await http.post(
        "/oauth/token",
        data={
            "grant_type": "authorization_code",
            "client_id": client_id,
            "redirect_uri": callback,
            "code_verifier": verifier,
            "code": result["code"][0],
        },
    )
    http.cookies.clear()
    http.headers.update(
        {
            "Authorization": "Bearer " + grant.raise_for_status().json()["access_token"],
            "MCP-Protocol-Version": "2025-06-18",
            "X-Yaji-Profile": "maintain",
            "X-Yaji-Require-Snapshot": "1",
            "Accept": "application/json, text/event-stream",
        }
    )
    client = YajiClient(http)
    required = {
        "yaji_whoami",
        "yaji_get_work",
        "yaji_get_guide",
        "yaji_list_my_issues",
        "yaji_get_issue",
    }
    if "yaji:feedback" in scopes:
        required.add("yaji_create_issue")
    user = await client.account(required, COMMUNITY_TOOLS | READ_TOOLS, scopes)
    assert user["id"] == expected and "yaji_create_download_ticket" not in client.available
    assert (
        "yaji_issue_upload_grant" not in client.available
        and "yaji_mark_notification_read" not in client.available
    )
    assert "yaji_list_my_issues" in await client.guide("maintain")
    return client, user


async def discover(site):
    version = (await site._json("/agent-kit/contract-examples.json"))["toolSchemaVersion"]
    assert type(version) is int and version > 0
    header = (await site.official_entry()).partition("\n---\n")[0]
    assert f'tool-schema-version: "{version}"' in (line.strip() for line in header.splitlines())
    cards = await site.search("周报", "")
    (card,) = [c for c in cards.items if c.title == "周报速写"]
    (selected,) = [v for v in (await site.versions(card.package)).items if v.is_default]
    assert selected.license == "MIT" and selected.source.version == "1.2.0"
    parsed, info = await site.download(selected.source)
    assert info.can_use and not info.missing_required and info.source == selected.source
    return {
        "scope": "Bingdi public gateway",
        "kind": "skill",
        "version": selected.source.version,
        "license": selected.license,
        "verifiedFiles": len(parsed.files),
        "missingRequired": info.missing_required,
        "installed": False,
    }


def text_of(version):
    (item,) = [f for f in version["files"] if f["path"] == "weekly.md"]
    data = item["text"].encode()
    assert item["sha256"] == "sha256:" + hashlib.sha256(data).hexdigest()
    return data.decode()


async def main(config):
    origin = config["origin"]
    assert re.fullmatch(r"https://127\.0\.0\.1:\d+", origin)
    assert re.fullmatch(r"yaji-p4-intentcycle-[a-f0-9]+", config["instance"])
    os.environ["YAJI_BASE_URL"] = os.environ["YAJI_PUBLIC_ORIGIN"] = origin
    # Settings are cached at import time by the Bingdi application.
    from app.services.yaji_community import CommunitySubmit, CommunityView, _inspect, _submit
    from app.services.yaji_reuse import _read_version
    from app.services.yaji_skills import YajiSkills

    site = YajiSkills()
    assert site.instance == origin
    async with httpx.AsyncClient(base_url=origin, trust_env=False, timeout=10) as http:
        session = (await http.get("/api/auth/session")).raise_for_status().json()
        assert session["instance"]["id"] == config["instance"]
        stage = config["stage"]
        if stage == "discover":
            return await discover(site)
        scopes = ["yaji:read"]
        if stage == "feedback":
            scopes.append("yaji:feedback")
        client, user = await connect(http, origin, scopes)
        if stage == "feedback":
            matches = await site._json("/api/works", params={"q": config["title"]})
            (work,) = [row for row in matches["items"] if row["title"] == config["title"]]
            wid, vid = work["id"], work["defaultVersionId"]
            pin, old, _ = await _read_version(site, wid, vid)
            assert pin.semver == "1.0.0" and "周四" in text_of(old)
            view = CommunityView(instance=origin, work_id=wid, version_id=vid, tab="issues")
            numbers = []
            for title, (visibility, body, missing) in CASES.items():
                assert missing not in text_of(old)
                current = await _inspect(client, user, view, listing=False)
                request = CommunitySubmit(
                    view=view,
                    revision=current["revision"],
                    acknowledged=True,
                    intent=dict(action="issue", title=title, body=body, visibility=visibility),
                )
                result = await _submit(client, user, request, current)
                numbers.append(result["number"])
            assert len(set(numbers)) == 2
            return {"feedback": 2, "boundToInitialVersion": True, "public": 1, "internal": 1}
        assert stage == "recheck" and "yaji_create_issue" not in client.available
        # Start with a fresh, read-only grant. No work ID, issue number, case or installation is inherited.
        rows = [
            row
            async for row in client.history("yaji_list_my_issues", role="author", limit=1)
            if row["workTitle"] == config["title"]
        ]
        assert len(rows) == 2 and {row["title"] for row in rows} == set(CASES)
        assert all(
            "body" not in row and "comments" not in row and row["state"] == "closed" for row in rows
        )
        ((wid, original, fixed),) = {
            (row["workId"], row["versionContextId"], row["fixedVersionId"]) for row in rows
        }
        assert original and fixed and original != fixed
        for row in rows:
            issue = (await client.call("yaji_get_issue", issueId=row["id"]))["issue"]
            proof = issue["authorVerification"]
            assert (
                proof["versionId"] == fixed
                and proof["outcome"] == "passed"
                and proof["verificationKind"] == "file_check"
            )
            async with httpx.AsyncClient(base_url=origin, trust_env=False) as public:
                anonymous = await public.get("/api/works/" + wid + "/issues/" + str(row["number"]))
            assert anonymous.status_code == (404 if row["visibility"] == "internal" else 200)
        previous, old, _ = await _read_version(site, wid, original)
        current, new, _ = await _read_version(site, wid, fixed)
        assert previous.semver == "1.0.0" and current.semver == "1.0.1"
        assert all(
            phrase not in text_of(old) and phrase in text_of(new) for _, _, phrase in CASES.values()
        )
        assert "周四" in text_of(new) and not new.get("evidence")
        return {
            "readOnly": True,
            "rediscovered": 2,
            "sameFixedVersion": True,
            "internalHidden": True,
            "oldUnchanged": True,
            "localFileChecksPassed": 2,
            "personalResultUploaded": False,
        }


if __name__ == "__main__":
    if not __debug__:
        raise SystemExit("Run without Python optimization")
    try:
        print(json.dumps(asyncio.run(main(json.load(sys.stdin)))))
    except Exception as exc:
        import traceback

        # Avoid returning credential-bearing HTTP exceptions or raw content.
        print(
            type(exc).__name__,
            [
                (os.path.basename(f.filename), f.lineno)
                for f in traceback.extract_tb(exc.__traceback__)[-4:]
            ],
            file=sys.stderr,
        )
        sys.exit(1)
