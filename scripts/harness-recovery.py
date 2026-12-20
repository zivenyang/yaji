#!/usr/bin/env python3
"""Exercise 0034 → 0035, restore to new volumes, then verify 0036 offline.

Run from the repository root with a local candidate package directory. The
candidate images are already loaded. Historical server binaries are rebuilt
from Git and mounted read-only in temporary copies of the release services.
"""
import argparse
import http.cookiejar
import json
import os
from pathlib import Path
import secrets
import socket
import subprocess
import tempfile
import urllib.error
import urllib.request

ROOT = Path(__file__).resolve().parents[1]
ENV = {k: v for k, v in os.environ.items() if not k.startswith(("YAJI_", "COMPOSE_"))}
ENV.update(NO_PROXY="127.0.0.1,localhost", no_proxy="127.0.0.1,localhost")
WORK = "/api/works/wk_seedweeklynotes"
FIX = "ver_seedweeklynotesv120"


def run(*args):
    return subprocess.check_output(args, env=ENV, text=True).strip()


def check(ok, description):
    if not ok:
        raise RuntimeError(description)
    print("PASS", description, flush=True)


def free_port():
    with socket.socket() as sock:
        sock.bind(("127.0.0.1", 0))
        return sock.getsockname()[1]


class Instance:
    def __init__(self, tmp, package, version, password):
        # Only the seeded migration exercise disables aggregation to compare
        # the restored snapshot against a stable count of analytics rows.
        self.project = "yaji-recovery-" + secrets.token_hex(8)
        self.package = package
        self.password = password
        self.env = tmp / (self.project + ".env")
        web, app, preview = free_port(), free_port(), free_port()
        self.url = f"http://127.0.0.1:{web}"
        self.env.write_text(
            f"""YAJI_COMPOSE_PROJECT={self.project}
YAJI_RELEASE_VERSION={version}
YAJI_INSTANCE_ID=yaji-recovery-test
YAJI_WEB_PORT={web}
YAJI_APP_DEBUG_PORT={app}
YAJI_PREVIEW_PORT={preview}
YAJI_PUBLIC_ORIGIN={self.url}
YAJI_PREVIEW_BASE_URL=http://localhost:{preview}
YAJI_DB_PASSWORD={secrets.token_hex(20)}
YAJI_SESSION_SECRET={secrets.token_hex(32)}
YAJI_S3_ACCESS_KEY={secrets.token_hex(8)}
YAJI_S3_SECRET_KEY={secrets.token_hex(20)}
YAJI_MODE=intranet
YAJI_ANALYTICS_ENABLED={'false' if password else 'true'}
YAJI_COOKIE_SECURE=false
YAJI_DB_SSLROOTCERT_HOST_FILE={package}/ca/empty-ca.pem
YAJI_GIT_CA_HOST_FILE={package}/ca/empty-ca.pem
YAJI_LDAP_CA_HOST_FILE={package}/ca/empty-ca.pem
"""
        )
        self.overlay = tmp / (self.project + ".json")
        self.options = ["--env", self.env, "--project", self.project, "--overlay", self.overlay]
        self.compose = ["docker", "compose", "--env-file", self.env, "-p", self.project]
        self.compose.extend(["-f", package / "docker-compose.yml", "-f", self.overlay])
        self.use_binaries(None)
        self.http = urllib.request.build_opener(
            urllib.request.ProxyHandler({}),
            urllib.request.HTTPCookieProcessor(http.cookiejar.CookieJar()),
        )
        self.csrf = ""

    def use_binaries(self, folder):
        config = {}
        if folder:
            config["services"] = {"app": {"volumes": [f"{folder}:/app:ro"]}}
        self.overlay.write_text(json.dumps(config))

    def start(self):
        run(*self.compose, "up", "--wait", "--wait-timeout", "70", "--pull", "never", "--no-build")

    def sql(self, sql):
        cmd = [*self.compose, "exec", "-T", "postgres", "psql", "-X", "-v", "ON_ERROR_STOP=1"]
        return run(*cmd, "-U", "yaji", "-d", "yaji", "-Atqc", sql)

    def request(self, endpoint, payload=None, method=None, *, missing=False):
        req = urllib.request.Request(
            self.url + endpoint,
            method=method,
            data=json.dumps(payload).encode() if payload is not None else None,
            headers={"Content-Type": "application/json", "X-CSRF-Token": self.csrf},
        )
        try:
            with self.http.open(req, timeout=10) as response:
                if missing:
                    raise RuntimeError("unexpectedly readable " + endpoint)
                return json.load(response)
        except urllib.error.HTTPError as exc:
            exc.close()
            if not missing or exc.code != 404:
                raise RuntimeError(f"{endpoint} HTTP {exc.code}") from exc

    def login(self):
        session = self.request("/api/auth/login", {"username": "linjian", "password": self.password})
        self.csrf = session["csrfToken"]

    def logout(self):
        self.request("/api/auth/logout", {})
        self.csrf = ""

    def head(self, expected):
        deps = self.request("/healthz?mode=ready")["dependencies"]
        check(
            deps["migrations"]["ok"]
            and deps["migrations"]["head"] == expected
            and self.sql("select max(version) from schema_migrations") == str(expected),
            f"migration head {expected}, healthy and current",
        )

    def archive(self, script, folder):
        cmd = [
            "bash",
            self.package / (script + ".sh"),
            *self.options,
            "--compose",
            self.package / "docker-compose.yml",
            "--out" if script == "backup" else "--backup",
            folder,
        ]
        subprocess.run(cmd, env=ENV, check=True)

    def cleanup(self):
        run(*self.compose, "down", "-v")
        for kind in ("container", "volume", "network"):
            if run(
                "docker",
                kind,
                "ls",
                "-aq" if kind == "container" else "-q",
                "--filter",
                "label=com.docker.compose.project=" + self.project,
            ):
                raise RuntimeError("leftover " + kind + " for " + self.project)


def create_fixture(src):
    subprocess.run(
        [*src.compose, "exec", "-T", "-e", "YAJI_DEV_PASSWORD", "app", "/app/yaji-seed"],
        env={**ENV, "YAJI_DEV_PASSWORD": src.password},
        check=True,
        stdout=subprocess.DEVNULL,
    )
    src.login()
    private_work = {"title": "恢复可见性验收", "kind": "doc", "summary": "演练"}
    private = src.request("/api/works", private_work)["id"]
    issues = []
    for title in ["核对周报模板", "核对内部说明"]:
        issue = src.request(
            WORK + "/issues",
            {"title": title, "visibility": "internal", "versionContextId": "ver_seedweeklynotesv110"},
        )["issue"]
        issues.append(issue["number"])
    src.request(
        f"{WORK}/versions/{FIX}/evidence",
        {"task": "历史记录 #1", "harness": "drill", "outcome": "passed"},
    )
    src.logout()
    return private, issues


def record_checks(src, issues):
    src.login()
    for number, outcome in zip(issues, ("passed", "failed")):
        src.request(
            f"{WORK}/versions/{FIX}/evidence",
            {
                "number": number,
                "task": "离线校验",
                "harness": "drill",
                "verificationKind": "isolated_run",
                "outcome": outcome,
            },
        )
        preview = src.request(f"{WORK}/versions/{FIX}/action-preview?action=resolve&number={number}")
        src.request(
            f"{WORK}/issues/{number}",
            {
                "state": "closed",
                "stateReason": "completed",
                "fixedVersionId": FIX,
                "expectedSnapshot": preview["snapshot"],
            },
            "PATCH",
        )
    src.logout()


def verify(src, private, issues):
    src.login()
    check(
        src.request("/api/works/" + private)["work"]["visibility"] == "private",
        "owner reads private work",
    )
    for number, outcome in zip(issues, ("passed", "failed")):
        issue = src.request(f"{WORK}/issues/{number}")["issue"]
        proof = issue["authorVerification"]
        check(
            issue["state"] == "closed"
            and issue["fixedVersionId"] == FIX
            and proof["versionId"] == FIX
            and proof["outcome"] == outcome
            and proof["verificationKind"] == "isolated_run",
            "independent Issue outcome " + outcome,
        )
    src.logout()
    for endpoint in ["/api/works/" + private, *(f"{WORK}/issues/{n}" for n in issues)]:
        src.request(endpoint, missing=True)
    public = src.request(WORK + "?version=" + FIX)["version"]["evidence"]
    check(
        [r["task"] for r in public if r["harness"] == "drill"] == ["历史记录 #1"],
        "anonymous 404 for private work and internal issues, legacy version evidence only",
    )


def drill(tmp, package, version):
    pwd = secrets.token_hex(18)
    src = Instance(tmp, package, version, pwd)
    try:
        src.use_binaries(tmp / "34/bin")
        src.start()
        src.head(34)
        private, issues = create_fixture(src)
        src.archive("backup", tmp / "before")
        check(
            json.loads((tmp / "before/metadata.json").read_text())["migrationHead"]["version"] == 34,
            "pre-upgrade backup at 0034",
        )
        src.use_binaries(tmp / "35/bin")
        src.start()
        src.head(35)
        check(
            src.sql(
                "select count(*) from version_evidence where client='drill' and issue_id is null and verification_kind is null"
            )
            == "1",
            "legacy evidence did not inherit an Issue",
        )
        record_checks(src, issues)
        src.archive("backup", tmp / "snapshot")
    finally:
        src.cleanup()

    # Restore after the source is gone, with independent credentials and volumes.
    target = Instance(tmp, package, version, pwd)
    try:
        target.use_binaries(tmp / "35/bin")
        target.archive("restore", tmp / "snapshot")
        target.head(35)
        verify(target, private, issues)
        target.use_binaries(None)
        target.start()
        target.head(36)
        verify(target, private, issues)
        admin = [*target.compose, "exec", "-T", "app", "/app/yaji-admin"]
        storage = json.loads(run(*admin, "verify-storage", "-json", "-object-limit", "0"))
        check(
            storage["verdict"] == "OK" and storage["objectsChecked"] > 0,
            "all objects readable after the second upgrade",
        )
    finally:
        target.cleanup()


def build_history(tmp, arch):
    for head, revision in [
        ("34", "25599eabb05781e61644d5f73a8e75b949ed136d"),
        ("35", "7e66388f0096012bfd1d73a92f1f9c9492285ae4"),
    ]:
        dest = tmp / head
        (dest / "bin").mkdir(parents=True)
        with tempfile.TemporaryFile() as archive:
            subprocess.run(
                ["git", "archive", revision, "backend"], cwd=ROOT, check=True, stdout=archive
            )
            archive.seek(0)
            subprocess.run(["tar", "-xf", "-", "-C", dest], check=True, stdin=archive)
        subprocess.run(
            [
                "go",
                "build",
                "-mod=vendor",
                "-trimpath",
                "-buildvcs=false",
                "-ldflags=-s -w",
                "-o",
                dest / "bin",
                "./cmd/yaji-admin",
                "./cmd/yajid",
                "./cmd/yaji-seed",
            ],
            cwd=dest / "backend",
            check=True,
            env={**ENV, "CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": arch},
        )
        # Only these three non-secret binaries are mounted. The service runs as non-root.
        (dest / "bin").chmod(0o755)
        for exe in (dest / "bin").iterdir():
            exe.chmod(0o755)


def cold_start(tmp, package, version):
    # Docker Desktop does not expose internal-only networks to host curl.
    # Exercise the installer on loopback, then repeat on a fresh internal LAN.
    stack = Instance(tmp, package, version, "")
    try:
        subprocess.run(["bash", package / "install.sh", *stack.options], env=ENV, check=True)
        subprocess.run(["bash", package / "verify-install.sh", "--env", stack.env], env=ENV, check=True)
        stack.head(36)
        check(stack.sql("select count(*) from users") == "0", "no accounts seeded on install")
    finally:
        stack.cleanup()

    stack = Instance(tmp, package, version, "")
    try:
        stack.overlay.write_text(json.dumps({"networks": {"default": {"internal": True}}}))
        stack.start()
        network = stack.project + "_default"
        check(
            run("docker", "network", "inspect", network, "-f", "{{.Internal}}") == "true",
            "isolated Docker network",
        )
        for service in ("frontend", "app", "rustfs", "postgres"):
            name = f"{stack.project}-{service}-1"
            networks = run("docker", "inspect", name, "-f", "{{json .NetworkSettings.Networks}}")
            check(list(json.loads(networks)) == [network], f"{service} attached only to internal LAN")

        def fetch(path):
            return run(
                *stack.compose, "exec", "-T", "frontend", "wget", "-qO-", "http://127.0.0.1" + path
            )

        health = json.loads(fetch("/healthz?mode=ready"))
        catalog = json.loads(fetch("/agent-kit/contract-examples.json"))
        check(
            health["status"] == "ok"
            and health["dependencies"]["migrations"]["head"] == 36
            and 'id="root"' in fetch("/")
            and catalog["toolSchemaVersion"] == 13,
            "offline frontend, v13 examples and 0036 API healthy",
        )
    finally:
        stack.cleanup()


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--package", required=True, type=Path, help="Unpacked local release directory")
    args = parser.parse_args()
    os.umask(0o077)
    package = args.package.resolve(strict=True)
    run("bash", ROOT / "scripts/release-build.sh", "--verify-package", package)
    info = dict(line.split("=", 1) for line in (package / "VERSION").read_text().splitlines())
    if info["build_mode"] == "layout-only":
        parser.error("A full package is required")
    with tempfile.TemporaryDirectory(prefix="yaji-recovery-", dir="/tmp") as folder:
        tmp = Path(folder)
        cold_start(tmp, package, info["version"])
        build_history(tmp, info["arch"].split("/")[1])
        drill(tmp, package, info["version"])
    print("PASS all projects, networks, temporary backups and volumes cleaned")


if __name__ == "__main__":
    main()
