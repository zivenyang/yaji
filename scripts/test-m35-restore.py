"""Exercise a preloaded M5 release on two fresh loopback-only Compose projects."""
import contextlib
import http.client
import http.cookiejar
import http.server
import json
import os
from pathlib import Path
import secrets
import socket
import ssl
import subprocess
import sys
import tempfile
import threading
import urllib.error
import urllib.request


class Proxy(http.server.BaseHTTPRequestHandler):
    def do_GET(self):
        conn = http.client.HTTPConnection("127.0.0.1", self.server.upstream, timeout=20)
        try:
            body = self.rfile.read(int(self.headers.get("content-length", "0")))
            conn.request(self.command, self.path, body, {**self.headers, "X-Forwarded-Proto": "https"})
            response = conn.getresponse()
            self.send_response(response.status)
            for k, v in response.getheaders():
                if k.lower() not in ("connection", "transfer-encoding", "content-length"):
                    self.send_header(k, v)
            data = response.read()
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)
        finally:
            conn.close()

    do_POST = do_GET

    def log_message(self, *args):
        pass


def main(package, work):
    env = {k: os.environ[k] for k in ("HOME", "PATH", "DOCKER_CONTEXT", "DOCKER_CONFIG") if k in os.environ}
    env["NO_PROXY"] = "localhost,127.0.0.1"
    env["CURL_CA_BUNDLE"] = str(work / "ca.pem")
    version = dict(line.split("=", 1) for line in (package / "VERSION").read_text().splitlines())["version"]
    def run(*command, stdin=None, reject=None):
        p = subprocess.run(command, input=stdin, env=env, cwd=package, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
        if reject:
            if not p.returncode or reject.encode() not in p.stdout:
                raise RuntimeError("expected restore gate did not reject as specified")
            return
        if p.returncode:
            stage = next((line[:80] for line in p.stdout.decode(errors="replace").splitlines()
                          if line.startswith(("FAIL ", "拒绝", "错误", "缺少", "ERROR"))), "")
            raise RuntimeError(f"{Path(command[1]).name} failed ({p.returncode}) {stage}")
        return p.stdout

    run("openssl", "req", "-newkey", "rsa:2048", "-x509", "-nodes", "-days", "1",
        "-subj", "/CN=localhost", "-addext", "subjectAltName=IP:127.0.0.1,DNS:localhost",
        "-keyout", work / "key", "-out", work / "ca.pem")
    tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    tls.load_cert_chain(work / "ca.pem", work / "key")
    ca = ssl.create_default_context(cafile=str(work / "ca.pem"))
    password = secrets.token_urlsafe(28)
    db, access, storage, session = [secrets.token_hex(22) for _ in range(4)]
    ports = set()
    def port():
        while True:
            with socket.socket() as s:
                s.bind(("127.0.0.1", 0))
                n = s.getsockname()[1]
                if n not in ports:
                    ports.add(n)
                    return n

    with contextlib.ExitStack() as cleanup:
        def instance():
            name = "ym35-" + secrets.token_hex(7)
            for kind in ("ps", "volume", "network"):
                args = ["ps", "-aq"] if kind=="ps" else [kind, "ls", "-q"]
                if run("docker", *args, "--filter", "label=com.docker.compose.project="+name).strip():
                    raise RuntimeError("project exists")
            proxy = cleanup.enter_context(http.server.ThreadingHTTPServer(("127.0.0.1", 0), Proxy))
            proxy.socket = tls.wrap_socket(proxy.socket, server_side=True)
            proxy.upstream = port()
            threading.Thread(target=proxy.serve_forever, daemon=True).start()
            cleanup.callback(proxy.shutdown)
            origin = "https://127.0.0.1:" + str(proxy.server_port)
            settings = dict(COMPOSE_PROJECT=name, INSTANCE_ID=name, RELEASE_VERSION=version,
                WEB_PORT=proxy.upstream, PREVIEW_PORT=port(), APP_DEBUG_PORT=port(), INTERNAL_PORT=port(), WRITE_PORT=port(),
                PUBLIC_ORIGIN=origin, PREVIEW_BASE_URL="https://preview.example.test",
                LOCAL_LOGIN="true", LOCAL_REGISTRATION="false", COOKIE_SECURE="true",
                DB_PASSWORD=db, S3_ACCESS_KEY=access, S3_SECRET_KEY=storage, SESSION_SECRET=session)
            envfile = work / (name + ".env")
            envfile.write_text("".join(f"YAJI_{key}={v}\n" for key,v in settings.items()))
            cleanup.callback(run, "docker", "compose", "--env-file", envfile, "-p", name, "-f",
                             package / "docker-compose.yml", "down", "-v")
            return name, envfile, origin

        def sql(statement):
            return run("docker", "compose", "--env-file", envfile, "-p", name, "-f",
                       package / "docker-compose.yml", "exec", "-T", "postgres", "psql",
                       "-U", "yaji", "-d", "yaji", "-qAt", "-v", "ON_ERROR_STOP=1",
                       stdin=statement.encode()).strip()

        def client(filename="session"):
            jar = http.cookiejar.MozillaCookieJar(str(work / filename))
            opener = urllib.request.build_opener(urllib.request.ProxyHandler({}),
                urllib.request.HTTPCookieProcessor(jar), urllib.request.HTTPSHandler(context=ca))
            def request(path, data=None, want=200, content="application/json"):
                headers = {"Content-Type": content, "Origin": origin}
                for cookie in jar:
                    if cookie.name == "yaji_csrf":
                        headers["X-CSRF-Token"] = cookie.value
                if isinstance(data, dict):
                    data = json.dumps(data).encode()
                try:
                    response = opener.open(urllib.request.Request(origin+path, data, headers), timeout=20)
                except urllib.error.HTTPError as exc:
                    response = exc
                if response.status != want:
                    raise RuntimeError(f"HTTP {response.status}, expected {want}")
                return json.load(response)
            return request, jar

        name, envfile, origin = instance()
        print("START isolated install", flush=True)
        run("bash", "install.sh", "--allow-preloaded-images", "--env", envfile)
        run("bash", "verify-install.sh", "--env", envfile)
        run("bash", "admin-init.sh", "--env", envfile, "--local", "curator", stdin=password.encode())
        admin_login = {"username":"curator", "password":password}
        admin, _ = client()
        admin("/api/auth/local/login", admin_login)
        manager = admin("/api/me")["user"]
        assert manager["role"] == "admin"
        login = {"username":"author", "password":secrets.token_hex(24)}
        run("bash", "admin-init.sh", "--env", envfile, "--local", "author", "--create",
            stdin=login["password"].encode())
        original, _ = client()
        original("/api/auth/local/login", login)
        user = original("/api/me")["user"]
        assert user["role"] == "member"
        work_id = original("/api/works", {"title":"Example", "kind":"site", "summary":"test", "tags":["test"]}, 201)["id"]
        route = "/api/works/" + work_id
        boundary = secrets.token_hex(12)
        form = (f'--{boundary}\r\nContent-Disposition: form-data; name="semver"\r\n\r\nv1.0.0\r\n'
                f'--{boundary}\r\nContent-Disposition: form-data; name="artifact"; filename="index.html"\r\n'
                'Content-Type: text/html\r\n\r\n<!doctype html><html><body>Test</body></html>\r\n'
                f'--{boundary}--\r\n').encode()
        v = original(route+"/versions",form,201,"multipart/form-data; boundary="+boundary)["version"]
        original(route+"/versions/"+v["id"]+"/publish", {})
        print("PASS install, bootstrap, private release",flush=True)
        # Synthetic historical evidence. No issuer, live credential or signing material.
        sql("""
            insert into m5_streams(stream,mode,issuer,instance_id,resource,endpoints_hash,received,head,checked_at)
            values('q','direct','https://source.invalid','art','https://works.invalid/mcp','hash',1,1,now());
            insert into m5_registrations(route,stream,client_id,label,profile,scope,fingerprint,key_ids,enabled)
            values('r','q','reader','reader','yaji-read-1','yaji:read','hash','{kid}',true);
            insert into m5_events values('q',1,'event','revoked');
            insert into m5_proofs(stream,purpose,issuer,jti_hash) values('q','user','https://source.invalid','old');
            insert into m5_tokens(token_hash,stream,route,epoch,user_id,identity_id,jti_hash,claims,expires_at)
            select 'fixture','q','r',1,user_id,id,'old','{"version":"m5-read-1","scope":"yaji:read"}',now()+interval '59 seconds'
            from user_identities limit 1;
            insert into write_registrations(route,profile,issuer,client_id,resource,received,head)
            values('fixture','yaji-direct-reviewed-write-v1','https://source.invalid','fixture-writer',
                   'https://works.invalid/mcp',1,1);
            insert into write_events values('fixture',1,'event','digest');
            insert into write_floors values('fixture','synthetic','subject.changed','',2);
            insert into reviewed_steps(business_key,route,user_id,identity_id,subject_hash,first_hash,
                       binding_hash,constraints,args_hash,state,operation_id,receipt)
            select 'fixture-step','fixture',i.user_id,i.id,'digest','first','binding','{}','args','committed',
                   'op_fixture',jsonb_build_object('operationId','op_fixture','work_id',w.id)
              from user_identities i join works w on w.owner_id=i.user_id where i.source='local' limit 1;
        """)
        backup = work / "backup"
        run("bash","backup.sh","--env",envfile,"--out",backup)
        meta = json.loads((backup/"metadata.json").read_text())
        assert meta["migrationHead"]["version"] == 45
        assert all(meta["tableCounts"][key] == 1 for key in ("reviewedSteps", "writeEvents", "writeFloors", "m5Streams", "m5Events", "m5Proofs", "m5Registrations"))
        print("PASS snapshot with synthetic write evidence",flush=True)
        name, envfile, origin = instance()
        args = ["--env",envfile,"--backup",backup,"--project",name]
        run("bash","restore.sh",*args)
        run("bash","verify-install.sh","--env",envfile)
        assert sql("""select count(*) from reviewed_steps s join write_registrations r using(route)
             join write_events e using(route) join write_floors f using(route)
             where s.receipt->>'operationId'='op_fixture' and s.state='committed'
             and e.seq=1 and f.value=2 and not r.enabled and r.epoch>1 and r.checked_at is null""") == b"1"
        assert sql("""select count(*) from m5_registrations join m5_streams using(stream) join m5_events using(stream)
          where received=1 and head=1 and checked_at is null and suspended and not enabled and epoch>1
          and not exists(select from m5_tokens where revoked_at is null)""") == b"1"
        print("PASS restore, object integrity, write evidence, dormant registration and installation checks",flush=True)
        original("/api/me",want=401)
        changes=work/"changes.json"
        changes.write_text(json.dumps({"cutoverId":name, "backup":{**{k:meta[k] for k in
            ("postgresDumpSha256","rustfsDataSha256","createdAt")}, "migrationHead":45},
            "reconciliation":{"scope":"isolated test","recordsSource":"single test driver",
            "missingRecords":False,"verifiedZeroChanges":True,"evidenceRefs":["driver:restore"]},"changes":[]}))
        cutover = ["bash","restore-cutover.sh",*args,"--schema","head45","--changes",changes]
        plan = json.loads(changes.read_text())
        for kind, flags in (("admin_demote", []), ("user_disable", ["--execute"])):
            invalid = {**plan, "changes":[{"kind":kind,"userId":manager["id"],"reason":"test"}],
                "reconciliation":{**plan["reconciliation"], "verifiedZeroChanges":False}}
            changes.write_text(json.dumps(invalid))
            run(*cutover, *flags, reject="变更后无符合当前网页登录策略的活跃管理员")
        changes.write_text(json.dumps(plan))
        run(*cutover)
        run(*cutover, "--execute")
        print("PASS head45, last admin demotion and disable blocked, replay verified", flush=True)
        verify = ["bash","verify-restore.sh",*args,"--base-url",origin,"--auth-verify","--private-work-id",work_id,
                  "--owner-id",user["id"],"--session-file",work/"session"]
        fresh, jar = client()
        fresh("/api/auth/local/login",login)
        assert fresh("/api/me")["user"]["id"] == user["id"]
        jar.save(ignore_discard=True)
        run(*verify, reject="FAIL  auth_admin ")
        fresh("/api/me",want=401)
        fresh, jar = client()
        fresh("/api/auth/local/login",login)
        jar.save(ignore_discard=True)
        restored_admin, admin_jar = client("admin")
        restored_admin("/api/auth/local/login",admin_login)
        assert restored_admin("/api/me")["user"]["id"] == manager["id"]
        admin_jar.save(ignore_discard=True)
        verify.extend(["--admin-session-file",work/"admin"])
        (work/"admin").chmod(0o644)
        run(*verify, reject="会话文件必须为本人所有")
        (work/"admin").chmod(0o400)
        run(*verify)
        fresh("/api/me",want=401)
        restored_admin("/api/me",want=401)
        print("PASS old session denied, re-login, owner 200, anonymous 404, admin 200, both logout 401")


if __name__ == "__main__":
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix="yaji-m35-") as directory:
        main(Path(sys.argv[1]).resolve(), Path(directory))
