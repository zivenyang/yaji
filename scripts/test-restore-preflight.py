"""Exercise restore.sh --preflight-only without starting or changing a stack."""
import hashlib
import json
import os
from pathlib import Path
import secrets
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parents[1]


def main():
    project = "yaji-preflight-" + secrets.token_hex(6)
    image = os.environ.get("YAJI_TEST_APP_IMAGE", "yaji-app:local")
    with tempfile.TemporaryDirectory(dir=ROOT, prefix=".preflight-") as directory:
        work = Path(directory)
        for name in ("postgres.dump", "rustfs-data.tar.gz"):
            (work / name).touch()
        digest = hashlib.sha256(b"").hexdigest()
        (work / "metadata.json").write_text(json.dumps({
            "postgresDumpSha256": digest, "rustfsDataSha256": digest,
        }, indent=2))
        envfile = work / "test.env"
        envfile.write_text("""YAJI_DB_PASSWORD=synthetic
YAJI_S3_ACCESS_KEY=example
YAJI_S3_SECRET_KEY=example-test-only
YAJI_SESSION_SECRET=example-test-only-session-secret-32bytes
YAJI_RELEASE_VERSION=example
YAJI_PUBLIC_ORIGIN=https://example.invalid
YAJI_PREVIEW_BASE_URL=https://preview.invalid
YAJI_LOCAL_LOGIN=true
YAJI_DELEGATION_ENABLED=false
""")
        base = {k: v for k, v in os.environ.items() if k in ("PATH", "HOME", "DOCKER_CONFIG", "DOCKER_CONTEXT")}
        base["TMPDIR"] = directory
        command = ["bash", "scripts/restore.sh", "--preflight-only", "--env", str(envfile),
                   "--project", project, "--backup", directory, "--app-image", image]

        def check(label, expected="", overlay=None, **env):
            args = command.copy()
            if overlay:
                path = work / "overlay.json"
                path.write_text(json.dumps({"services": {"app": overlay}}))
                args += ["--overlay", str(path)]
            run = subprocess.run(args, cwd=ROOT, env={**base, **env}, text=True,
                                 stderr=subprocess.STDOUT, stdout=subprocess.PIPE)
            if ((run.returncode != 0) != bool(expected) or (expected or "PREFLIGHT PASS") not in run.stdout
                    or "dsn-marker" in run.stdout):
                raise SystemExit(f"preflight failed for {label} (exit {run.returncode})")
            print("PASS", label)

        local = "postgres://yaji:dsn-marker@postgres:5432/yaji"
        for compose in ("docker-compose.yml", "deploy/release/docker-compose.yml"):
            command.extend(["--compose", compose])
            check(compose)
            check("local TLS", YAJI_DATABASE_URL=local+"?sslmode=verify-full&sslrootcert=/etc/db-ca.pem")
            for url in (local.replace("@postgres", "@other.invalid"), local.replace("5432", "5433"),
                        local+"_other", local+"?host=other.invalid", local+"?dbname=other", local+"?service=other"):
                check("wrong database", "YAJI_DATABASE_URL", YAJI_DATABASE_URL=url)
            check("M5 enabled", "YAJI_M5_FILE", YAJI_M5_FILE="/run/yaji-identity/m5.json")
            check("writers enabled", "YAJI_WRITERS_FILE", YAJI_WRITERS_FILE="/run/yaji-identity/writers.json")
            check("direct enabled", "YAJI_DIRECT_ENABLED", YAJI_DIRECT_ENABLED="true")
            check("missing login", "登录来源", YAJI_LOCAL_LOGIN="false")
            check("delegation enabled", "YAJI_DELEGATION_ENABLED", YAJI_DELEGATION_ENABLED="true")
            check("overlay", "YAJI_DELEGATION_ENABLED", {"environment": {"YAJI_DELEGATION_ENABLED": "true"}})
            check("overridden host", "禁止覆盖 postgres 主机名", {"extra_hosts": ["postgres:192.0.2.7"]})
            del command[-2:]


if __name__ == "__main__":
    main()
