#!/usr/bin/env python3
"""Mock LDAP 端到端验收（真实 LDAPS 协议，通过雅集 HTTP 走完登录/绑定/禁用/OAuth）。

运行前先 `bash scripts/ldap-test-up.sh`。脚本只操作专用 compose 项目
yaji-ldaptest；默认不清理，便于人工检查。合成账号见 deploy/ldap-test。

覆盖：
  首次目录开户、重复登录、显式绑定、同名/同邮箱不合并、错误/空密码、
  准入拒绝、绑定冲突、LDAP-only OAuth、禁用账号、目录不可达时本地登录不受影响。
不覆盖（见 docs/ldap.md）：真实组织 LDAP/AD、错误 CA/主机名的 HTTP 层映射
（由 internal/ldap 集成测试对真实 LDAPS 覆盖）、生产目录容量/限速。
"""
from __future__ import annotations

import argparse
import os
import secrets
import subprocess
import sys
import time
import urllib.parse

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "acceptance"))
from yaji_http import ApiError, Client, Reporter  # noqa: E402

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PROJECT = "yaji-ldaptest"
LDAP_PASSWORD = os.environ.get("YAJI_MOCK_LDAP_USER_PASSWORD", "mock-ldap-user-pass-123")
LOCAL_PASSWORD = os.environ.get("YAJI_DEV_PASSWORD", "yaji-dev-only")


def expect_api_error(fn, status: int, code: str):
    try:
        fn()
    except ApiError as err:
        if err.status != status or err.code != code:
            raise AssertionError(f"期望 {status}/{code}，实际 {err.status}/{err.code}: {err.message}") from err
        return err
    raise AssertionError(f"期望 HTTP {status}/{code}，但请求成功")


def compose(*args: str) -> None:
    env = dict(os.environ)
    env["COMPOSE_FILE"] = "docker-compose.yml:deploy/ldap-test/compose.override.yml"
    subprocess.run(["docker", "compose", "-p", PROJECT, "--profile", "stack", "--profile", "ldap-test", *args],
                   cwd=ROOT, env=env, check=True, stdout=subprocess.DEVNULL, stderr=subprocess.STDOUT)


def wait_ldap_healthy(timeout: int = 90) -> None:
    container = f"{PROJECT}-mock-ldap-1"
    for _ in range(timeout):
        out = subprocess.run(["docker", "inspect", "-f", "{{.State.Health.Status}}", container],
                             capture_output=True, text=True)
        if out.stdout.strip() == "healthy":
            return
        time.sleep(1)
    raise RuntimeError("Mock LDAP 未恢复健康")


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("--base", default=os.environ.get("YAJI_LDAP_TEST_BASE", "http://127.0.0.1:18180"))
    parser.add_argument("--skip-docker", action="store_true", help="不执行目录不可达/恢复操作")
    parser.add_argument("--reset", action="store_true", help="先重建专用项目 yaji-ldaptest（会删除该项目数据）")
    args = parser.parse_args()

    if args.reset:
        subprocess.run(["bash", "scripts/ldap-test-down.sh"], cwd=ROOT, check=True)
        subprocess.run(["bash", "scripts/ldap-test-up.sh"], cwd=ROOT, check=True)

    report = Reporter("Mock LDAP 验收")
    run = secrets.token_hex(3)
    admin = Client(args.base)
    local = Client(args.base)

    report.check("实例声明 LDAP 已配置", lambda: (_ for _ in ()).throw(AssertionError("ldapEnabled=false"))
                 if not local.instance().get("ldapEnabled") else True)

    local_user = report.check("本地账号登录不受 LDAP 影响", lambda: local.login_local("linjian", LOCAL_PASSWORD)["user"])
    local_id = (local_user or {}).get("id")
    if not local_id:
        return report.finish()

    # ---- 首次目录开户 / 重复登录 / 无本地密码 ----
    alice = Client(args.base)
    first = report.check("目录准入用户首次登录创建普通成员账号", lambda: alice.login_ldap("alice", LDAP_PASSWORD)["user"])
    alice_id = (first or {}).get("id")
    if first:
        report.check("首次目录账号为普通成员", lambda: True if first.get("role") == "member" else (_ for _ in ()).throw(AssertionError(first.get("role"))))
        report.check("首次目录账号不要求先注册本地密码", lambda: True if alice.get("/api/me") else (_ for _ in ()).throw(AssertionError("no me")))
        report.check("LDAP-only 账号不能用本地密码入口登录", lambda: expect_api_error(
            lambda: Client(args.base).login_local("alice", LDAP_PASSWORD), 401, "invalid_credentials"))
        report.check("重复登录沿用同一雅集账号 ID", lambda: True if Client(args.base).login_ldap("alice", LDAP_PASSWORD)["user"]["id"] == alice_id else (_ for _ in ()).throw(AssertionError("账号 ID 变化")))
    report.check("错误密码不创建会话", lambda: expect_api_error(lambda: Client(args.base).login_ldap("alice", "wrong-password"), 401, "invalid_credentials"))
    report.check("空密码在本地拒绝", lambda: expect_api_error(lambda: Client(args.base).login_ldap("alice", ""), 400, "invalid"))
    report.check("非准入目录用户被拒绝", lambda: expect_api_error(lambda: Client(args.base).login_ldap("bob", LDAP_PASSWORD), 403, "ldap_not_admitted"))

    # ---- 同名 / 同邮箱不合并 ----
    same_name_client = Client(args.base)
    same_name = report.check("同名目录账号创建独立账号（不合并）", lambda: same_name_client.login_ldap("linjian", LDAP_PASSWORD)["user"])
    if same_name:
        report.check("同名目录账号 ID 与本地账号不同", lambda: True if same_name["id"] != local_id else (_ for _ in ()).throw(AssertionError("错误合并")))
        report.check("同名目录账号用户名自动区分", lambda: True if same_name["username"] != "linjian" else (_ for _ in ()).throw(AssertionError("用户名相同")))
    mirror = Client(args.base)
    mirror_user = report.check("同邮箱目录账号创建独立账号（不合并）", lambda: mirror.login_ldap("mirror", LDAP_PASSWORD)["user"])
    if mirror_user:
        report.check("同邮箱目录账号 ID 与本地账号不同", lambda: True if mirror_user["id"] != local_id else (_ for _ in ()).throw(AssertionError("错误合并")))
    report.check("本地账号登录与作品不受目录同名/同邮箱影响", lambda: True if Client(args.base).login_local("linjian", LOCAL_PASSWORD)["user"]["id"] == local_id else (_ for _ in ()).throw(AssertionError("本地账号变化")))

    # ---- 显式绑定：原账号 ID/作品不变 ----
    bind_username = f"bind{run}"
    binder = Client(args.base)
    bind_user = report.check("本地账号先以原身份登录", lambda: binder.register_local(bind_username, "绑定测试", "bind-local-pass-123")["user"])
    bind_id = (bind_user or {}).get("id")
    work = report.check("绑定前创建作品", lambda: binder.create_work("绑定保留作品")["id"])
    if bind_id:
        report.check("未登录不能绑定目录身份", lambda: expect_api_error(
            lambda: Client(args.base).bind_ldap("binder", LDAP_PASSWORD), 401, "unauthorized"))
        report.check("错误目录密码不能绑定", lambda: expect_api_error(
            lambda: binder.bind_ldap("binder", "wrong-password"), 401, "invalid_credentials"))
        report.check("显式绑定目录身份成功", lambda: True if any(
            item.get("provider") == "ldap" and item.get("status") == "active"
            for item in binder.bind_ldap("binder", LDAP_PASSWORD)["identities"]) else (_ for _ in ()).throw(AssertionError("未出现 ldap 身份")))
        report.check("绑定后沿用原账号 ID", lambda: True if binder.me()["user"]["id"] == bind_id else (_ for _ in ()).throw(AssertionError("账号 ID 变化")))
        works = [item.get("id") for item in binder.my_works().get("items", [])]
        report.check("绑定后作品仍归属原账号", lambda: True if work in works else (_ for _ in ()).throw(AssertionError(f"作品丢失: {work} not in {works}")))
        report.check("同一账号不能重复绑定第二个目录身份", lambda: expect_api_error(
            lambda: binder.bind_ldap("alice", LDAP_PASSWORD), 409, "ldap_already_bound"))

    other = Client(args.base)
    other_username = f"other{run}"
    report.check("另一本地账号已登录", lambda: other.register_local(other_username, "冲突测试", "other-local-pass-123")["user"])
    report.check("同一目录身份不能绑定第二个账号", lambda: expect_api_error(
        lambda: other.bind_ldap("binder", LDAP_PASSWORD), 409, "identity_already_bound"))
    report.check("绑定冲突不改变目标账号 ID", lambda: True if other.me()["user"]["username"] == other_username else (_ for _ in ()).throw(AssertionError("账号被改动")))
    if alice_id:
        report.check("LDAP-only 账号不能作为绑定目标", lambda: expect_api_error(
            lambda: alice.bind_ldap("binder", LDAP_PASSWORD), 409, "local_password_required"))

    # ---- LDAP-only OAuth：目录账号完成授权、续期、撤销 ----
    oauth_client = Client(args.base)
    redirect_uri = "http://localhost:19999/callback"
    client_id = report.check("注册 OAuth 公共客户端", lambda: oauth_client.oauth_register("ldap-acceptance", redirect_uri))
    verifier = secrets.token_urlsafe(48)
    tokens: dict = {}

    def ldap_oauth_flow():
        page_client = Client(args.base)
        state_token, _ = page_client.oauth_authorize_get(client_id, redirect_uri, verifier, secrets.token_hex(8))
        status, query, _ = page_client.oauth_authorize_post(state_token, username="alice", password=LDAP_PASSWORD, use_ldap=True)
        if status not in (302, 303) or not query or "code" not in query:
            raise AssertionError(f"授权失败: status={status} query={query}")
        tokens.update(page_client.oauth_token(client_id, query["code"], redirect_uri, verifier))
        return tokens

    report.check("LDAP-only 账号在 OAuth 授权页完成目录登录并授权", lambda: True if ldap_oauth_flow().get("access_token") else (_ for _ in ()).throw(AssertionError("无 access token")))
    if tokens:
        report.check("LDAP-only OAuth 令牌可调用官方 MCP", lambda: True if oauth_client.mcp_tool(tokens["access_token"], "yaji_whoami").get("object", {}).get("user", {}).get("id") == alice_id else (_ for _ in ()).throw(AssertionError("whoami 不匹配 alice")))
        refreshed = report.check("刷新令牌可续期", lambda: oauth_client.oauth_refresh(client_id, tokens["refresh_token"]))
        if refreshed:
            new_access = refreshed["access_token"]
            report.check("续期后的访问令牌可用", lambda: True if oauth_client.mcp_tool(new_access, "yaji_whoami") else (_ for _ in ()).throw(AssertionError("不可用")))
            oauth_client.oauth_revoke(client_id, new_access)
            report.check("撤销访问令牌后 MCP 拒绝", lambda: expect_api_error(
                lambda: oauth_client.mcp_tool(new_access, "yaji_whoami"), 401, "invalid_token"))

    # ---- 禁用账号：本地/LDAP/会话/OAuth 全部失效 ----
    report.check("管理员登录", lambda: admin.login_local("admin", LOCAL_PASSWORD)["user"])
    members = report.check("读取成员列表", lambda: admin.admin_members())
    if members and alice_id:
        report.check("禁用目录首登账号", lambda: admin.disable_member(alice_id, "LDAP 验收：禁用账号"))
        report.check("禁用后已有会话失效", lambda: expect_api_error(lambda: alice.me(), 401, "unauthorized"))
        report.check("禁用后 LDAP 新登录被拒绝", lambda: expect_api_error(lambda: Client(args.base).login_ldap("alice", LDAP_PASSWORD), 403, "account_disabled"))
        report.check("禁用后旧的 MCP 授权失效", lambda: expect_api_error(
            lambda: oauth_client.mcp_tool(tokens["access_token"], "yaji_whoami"), 401, "invalid_token") if tokens else (_ for _ in ()).throw(AssertionError("缺少 token")))
        report.check("重新启用账号", lambda: admin.enable_member(alice_id, "LDAP 验收：恢复账号"))
        report.check("恢复后 LDAP 可再次登录", lambda: True if Client(args.base).login_ldap("alice", LDAP_PASSWORD)["user"]["id"] == alice_id else (_ for _ in ()).throw(AssertionError("ID 变化")))

    # ---- 目录不可达时本地登录不受影响 ----
    if not args.skip_docker:
        report.note("目录不可达测试会短暂停止专用项目 yaji-ldaptest 的 mock-ldap 容器")
        compose("stop", "mock-ldap")
        try:
            report.check("目录不可达时 LDAP 登录返回可用性错误", lambda: expect_api_error(
                lambda: Client(args.base).login_ldap("alice", LDAP_PASSWORD), 503, "ldap_unavailable"))
            report.check("目录不可达时本地登录仍可用", lambda: True if Client(args.base).login_local("linjian", LOCAL_PASSWORD)["user"]["id"] == local_id else (_ for _ in ()).throw(AssertionError("本地登录失败")))
        finally:
            compose("start", "mock-ldap")
            wait_ldap_healthy()
        report.check("目录恢复后 LDAP 登录恢复", lambda: True if Client(args.base).login_ldap("alice", LDAP_PASSWORD)["user"]["id"] == alice_id else (_ for _ in ()).throw(AssertionError("恢复失败")))
    else:
        report.note("已跳过目录不可达/恢复检查（--skip-docker）")

    report.note("真实组织 LDAP/AD、生产目录容量与限速未联调；本结果为 Mock LDAP + 合成账号。")
    report.note("错误 CA/主机名由 internal/ldap 集成测试对真实 LDAPS 覆盖，HTTP 状态映射由单元测试覆盖。")
    return report.finish()


if __name__ == "__main__":
    sys.exit(main())
