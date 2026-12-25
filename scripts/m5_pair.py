"""Run only inside the disposable test-m5-peers.sh checkout."""
import asyncio
import hashlib
import os
import secrets
import socket
import json
import ssl
import subprocess
import tempfile
from contextlib import AsyncExitStack, ExitStack, asynccontextmanager
from types import SimpleNamespace
from pathlib import Path
from urllib.parse import urlsplit

import asyncpg
import pytest
from app.auth.password import hash_password
from app.connectors import lifecycle, registry
from app.oiam import internal
from tests import verify_yaji_joint as joint, verify_direct_yaji as direct
from tests.test_connectors import invoke

runtime, signing = direct.runtime, direct.signing
test_session_factory, test_session = joint.test_session_factory, joint.test_session
pytestmark = [pytest.mark.integration, pytest.mark.timeout(100)]


@pytest.fixture(params=["direct", "central"])
def work(request):
    with tempfile.TemporaryDirectory(dir="/tmp") as name:
        base = Path(name)
        databases = ("cloud", "rp") + (("issuer",) if request.param == "central" else ())
        with joint.postgres(base, databases):
            yield base


async def issuer(stack, peers, lab, s, db, change, work):
    lab.folder = Path(os.environ["M3_BIN_DIR"])
    source = peers.certificate("source", peers.SOURCE, lab.ca)
    auth = peers.certificate("issuer", peers.wire.CENTRAL, lab.ca)
    web = peers.certificate("web", None, lab.pub)
    for name, value in dict(
        oiam_bridge_enabled=True, oiam_ca_file=source["ca"], oiam_cert_file=source["cert"],
        oiam_key_file=source["key"], oiam_public_origin=peers.port(), oiam_issuer=lab.issuer,
        oiam_internal_origin=lab.oa, oiam_listen_port=0,
    ).items():
        change.setattr(s, name, value)
    server = await stack.enter_async_context(await internal.listen(s, db))
    lab.env = dict(
        OIAM_DATABASE_URL=f"postgres://test@localhost/issuer?host={work}&sslmode=disable",
        OIAM_M5="1", OIAM_ISSUER=lab.issuer, OIAM_AI_CLOUD_INTERNAL_ORIGIN=joint.origin(server),
        OIAM_INTERNAL_LISTEN_ADDR=lab.oa[8:], OIAM_LISTEN_ADDR=lab.issuer[8:],
        OIAM_AI_CLOUD_ORIGIN=s.oiam_public_origin,
        OIAM_MASTER_KEY_FILE=peers.put("master", secrets.token_hex(32).encode()),
        OIAM_TLS_CERT_FILE=web["cert"], OIAM_TLS_KEY_FILE=web["key"],
        OIAM_INTERNAL_CA_FILE=auth["ca"], OIAM_INTERNAL_CERT_FILE=auth["cert"],
        OIAM_INTERNAL_KEY_FILE=auth["key"],
    )
    lab.admin("migrate")
    for app in (peers.A, peers.B):
        lab.admin("m5-client", app)
        lab.admin("m5-client-state", app, "on")
    lab.restart(True)


@asynccontextmanager
async def paired_stack(runtime, client, monkeypatch, work, mode, test_session_factory, *, extend=None):
    """Start the product pair, optionally adding more registrations before startup."""
    central = mode == "central"
    r, s = runtime, runtime.settings
    uid = str(r.user.id)
    monkeypatch.syspath_prepend(str(joint.ROOT.parent / "oiam/scripts"))
    import m5_peers as peers

    monkeypatch.setattr(peers, "USER", uid)
    monkeypatch.chdir(work)
    for field, value in dict(yaji_mcp_mode="oauth", yaji_base_url="", yaji_public_origin="",
                             yaji_mcp_pilot_users=()).items():
        monkeypatch.setattr(s, field, value)
    async with AsyncExitStack() as stack:
        processes = stack.enter_context(ExitStack())
        lab = peers.Lab(processes, mode)
        if central:
            await issuer(stack, peers, lab, s, test_session_factory, monkeypatch, work)
        cfg = lab.resource("art", [peers.A, peers.B] if central else [peers.A], prepare_only=True)
        site = lab.origins["art"]
        sub = uid if central else "local-user"
        reg = lab.peers[peers.A, "art"].copy()
        for k in ("target", "password_file", "database", "sub"):
            reg.pop(k, None)
        scopes = ["yaji:read"]
        if central:
            reg["handoffs"] = {peers.B: {uid: scopes}}
        reg.update(internal=cfg["internal"], enabled=True, instance_id="art", service_id="yaji",
                   display_name="雅集", profile="yaji-read-1", mode=mode, origin=site,
                   iss=lab.issuer, scopes=scopes, users={uid: dict(sub=sub, scopes=scopes)})
        inventory = [reg]
        if extend is not None:
            await extend(lab, inventory, stack)
        monkeypatch.setattr(s, "connectors_file", peers.put("sites.json", dict(
            version=registry.VERSION, instances=inventory)))
        connectors = await stack.enter_async_context(AsyncExitStack())
        await lifecycle.start(connectors, s, test_session_factory)
        assert not registry.unavailable

        def stream(art):
            clients = []
            for entry in art["registrations"]:
                target = entry["target"]
                cid = target["client_id"]
                clients.append(dict(client_id=cid, display_name=cid, client_jwks=entry["client_jwks"],
                                    enabled=True, provision="allowlisted-member" if cid == peers.A else "prebound",
                                    subjects=[sub], scope=scopes[0], profile=reg["profile"]))
            return dict(version=registry.VERSION, mode=mode, iss=target["iss"], instance_id="art",
                        resource=site+"/mcp", authority=entry["authority"], internal=art["internal"],
                        listen=art["internal"][8:], ca_file=art["ca"], cert_file=art["cert"],
                        key_file=art["key"], clients=clients)

        streams = [stream(cfg)]
        if central:
            assistant = lab.peers[peers.B, "art"]
        else:
            # Independent local authority, CA, issuer and key. Same public resource.
            with tempfile.TemporaryDirectory(dir=work) as other:
                with monkeypatch.context() as patch:
                    patch.chdir(other)
                    local = peers.Lab(processes, mode)
                    assistant_cfg = local.resource("art", [peers.B], prepare_only=True)
                    assistant = local.peers[peers.B, "art"]
                    assistant["target"]["resource"] = site + "/mcp"
                    assistant["public_ca"] = lab.pub[2]
                    assistant["database"] = str(work / "assistant.db")
                    streams.append(stream(assistant_cfg))
                    # Keep the authority material for the lifetime of this test.
                    for key in ("cert", "key", "ca", "client_key", "user_key", "password_file"):
                        assistant[key] = peers.put(str(work / ("b-" + key)), Path(assistant[key]).read_bytes())
                    for key in ("cert_file", "key_file", "ca_file"):
                        streams[1][key] = peers.put(str(work / key), Path(streams[1][key]).read_bytes())
                    entry = streams[1]["clients"][0]
                    entry["client_jwks"] = peers.put(str(work / "b.json"), Path(entry["client_jwks"]).read_bytes())

        port = joint.port()

        async def proxy(reader, writer):
            upstream, send = await asyncio.open_connection("127.0.0.1", port)
            await asyncio.gather(joint.relay(reader, send), joint.relay(upstream, writer))

        ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
        ctx.load_cert_chain(cfg["public_cert"], cfg["public_key"])
        await stack.enter_async_context(await asyncio.start_server(proxy, "127.0.0.1", urlsplit(site).port, ssl=ctx))
        storage = await stack.enter_async_context(await asyncio.start_server(joint.bucket, "127.0.0.1", 0))
        env = dict(
            YAJI_DATABASE_URL=f"postgres://test@localhost/rp?host={work}&sslmode=disable",
            YAJI_PUBLIC_ORIGIN=site, YAJI_LOCAL_LOGIN="true", YAJI_ADDR=f"127.0.0.1:{port}",
            YAJI_COOKIE_SECURE="true", YAJI_S3_ENDPOINT=joint.origin(storage).replace("https:", "http:"),
            YAJI_S3_ACCESS_KEY=secrets.token_hex(12), YAJI_S3_SECRET_KEY=secrets.token_hex(32),
            YAJI_PREVIEW_ADDR=f"127.0.0.1:{joint.port()}", YAJI_PREVIEW_ENABLED="false",
            YAJI_SESSION_SECRET=secrets.token_hex(32), YAJI_M5_FILE=peers.put("m5.json", dict(streams=streams)),
        )
        binaries = Path(os.environ["M3_BIN_DIR"])
        if not central:
            # A third, unavailable private listener cannot break either live peer.
            occupied = processes.enter_context(socket.socket())
            occupied.bind(("127.0.0.1", 0))
            occupied.listen()
            folder = work / "offline"
            folder.mkdir()
            with monkeypatch.context() as patch:
                patch.chdir(folder)
                offline = peers.Lab(processes, mode)
                cfg_off = offline.resource("art", [peers.B], prepare_only=True)
                broken = stream(cfg_off)
                broken["listen"] = "127.0.0.1:" + str(occupied.getsockname()[1])
                streams.append(broken)
            peers.put("m5.json", dict(streams=streams))
        child = subprocess.Popen([binaries / "yajid"], env=env, cwd=work, stdout=subprocess.DEVNULL,
                                 stderr=subprocess.DEVNULL)
        processes.callback(peers.stop, child)
        async with asyncio.timeout(12):
            while True:
                assert child.poll() is None
                try:
                    _, writer = await asyncio.open_connection("127.0.0.1", port)
                    writer.close()
                    break
                except OSError:
                    await asyncio.sleep(.05)
        db = await asyncpg.connect(user="test", database="rp", host=str(work))
        stack.push_async_callback(db.close)
        assert await db.fetchval("select max(version) from schema_migrations") == 45
        r.password = secrets.token_urlsafe(24)
        r.user.password_hash = hash_password(r.password)
        await r.db.commit()
        login = await joint.sign_in(r, client, "local", monkeypatch)
        yield SimpleNamespace(connectors=connectors, lab=lab, assistant=assistant, db=db, login=login, env=env,
                              binaries=binaries, sub=sub, processes=processes, peers=peers,
                              local=None if central else local, offline=None if central else offline)


async def test_pair(runtime, client, monkeypatch, work, request, signing, test_session_factory):
    mode = request.node.callspec.params["work"]
    central = mode == "central"
    r, s = runtime, runtime.settings
    uid = str(r.user.id)
    scopes = ["yaji:read"]
    async with paired_stack(r, client, monkeypatch, work, mode, test_session_factory) as pair:
        lab, assistant, db, login = pair.lab, pair.assistant, pair.db, pair.login
        env, binaries, sub = pair.env, pair.binaries, pair.sub
        processes, peers, local, offline = pair.processes, pair.peers, pair.local, pair.offline
        async with r.connect(login):
            async def cloud():
                return await invoke(r, client, "art", "yaji_list_my_works")

            first = await cloud()
            assert first.status_code == 200 and first.json()["items"] == []
            member = await db.fetchval("select id from users")
            await db.execute("insert into works(id,owner_id,title,slug,kind,created_at,updated_at) "
                             "values('wk_local',$1,'Alpha','demo','doc',now(),now())", member)
            assert (await cloud()).json()["items"] == [dict(work_id="wk_local")]
            iid = secrets.token_urlsafe(24)
            if central:
                headers = {"Authorization": "Bearer " + login, "X-Bingdi-Confirm": "1",
                           "Origin": s.oiam_public_origin}
                body = dict(connector_id="art", client_id=peers.B, scope=scopes[0], interaction_id=iid)
                grant = await client.post("/api/v1/connectors/handoff", headers=headers, json=body)
                assert grant.status_code == 200
                issued = await asyncio.to_thread(peers.assistant.issue, assistant, iid, grant.json()["context_code"])
            else:
                subprocess.run([binaries / "yaji-admin", "m5-bind", "-issuer", local.issuer,
                                "-member", member, "-subject", sub], env=env, check=True)
                authority = peers.assistant.LocalAuthority(assistant)
                processes.callback(authority.server.shutdown)
                issued = await asyncio.to_thread(authority.issue, iid)
            ticket, end = await asyncio.to_thread(peers.assistant.exchange, assistant, issued)

            async def query():
                return await asyncio.to_thread(peers.assistant.query, assistant, ticket, end, {})

            result = await query()
            assert result == dict(member_id=member, items=[dict(id="wk_local", title="Alpha")])
            assert await db.fetchval("select count(*) from users") == 1
            if central:
                lab.admin("m5-policy", uid, peers.B, "art", "yaji-read-1", scopes[0], "off")
            else:
                authority.revoke()
            async with asyncio.timeout(10):
                while not await db.fetchval(
                    "select exists(select from m5_events e join m5_tokens t using(stream,jti_hash) "
                    "join m5_registrations r using(stream,route) where r.client_id=$1 "
                    "and t.jti_hash=$2 and t.revoked_at is not null)",
                    peers.B, hashlib.sha256(issued["jti"].encode()).hexdigest()
                ):
                    await asyncio.sleep(.1)
            with pytest.raises(peers.wire.Failure):
                await query()
            assert (await cloud()).json()["items"] == [dict(work_id="wk_local")]
            def admin(*args):
                return subprocess.check_output([binaries / "yaji-admin", *args], env=env)
            status = [json.loads(line) for line in admin("m5-status").splitlines()]
            assert len(status) == (2 if central else 3)
            if not central:
                assert not next(x for x in status if x["issuer"] == offline.issuer)["ready"]
            route = next(x for x in status if x["client_id"] == peers.A)["route"]
            assert any(json.loads(line)["kind"] == "m5_read" for line in admin("clients").splitlines())
            admin("m5-suspend", "-route", route)
            assert (await cloud()).status_code != 200
            admin("m5-resume", "-route", route)
            await asyncio.sleep(3)
            assert (await cloud()).status_code == 200
