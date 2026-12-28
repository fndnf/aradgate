#!/usr/bin/env python3

import base64
import hashlib
import hmac
import http.cookiejar
import io
import json
import os
import shutil
import socket
import struct
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.parse
import urllib.request
import zipfile


def totp_now(secret_b32: str, step_offset: int = 0) -> str:
    pad = "=" * ((8 - len(secret_b32) % 8) % 8)
    key = base64.b32decode(secret_b32.upper() + pad)
    counter = int(time.time() // 30) + step_offset
    msg = struct.pack(">Q", counter)
    digest = hmac.new(key, msg, hashlib.sha1).digest()
    off = digest[-1] & 0x0F
    code = (struct.unpack(">I", digest[off : off + 4])[0] & 0x7FFFFFFF) % 1_000_000
    return f"{code:06d}"


def free_port() -> int:
    with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
        s.bind(("127.0.0.1", 0))
        return s.getsockname()[1]


class Client:
    def __init__(self, base_url: str):
        self.base_url = base_url.rstrip("/")
        self.cj = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.cj))

    def req(self, method: str, path: str, body=None, headers=None):
        hdrs = dict(headers or {})
        data = None
        if body is not None:
            if isinstance(body, (bytes, bytearray)):
                data = bytes(body)
            else:
                data = json.dumps(body).encode("utf-8")
                hdrs.setdefault("Content-Type", "application/json")
        req = urllib.request.Request(self.base_url + path, data=data, headers=hdrs, method=method)
        try:
            with self.opener.open(req, timeout=15) as resp:
                raw = resp.read()
                ct = resp.headers.get("Content-Type", "")
                if "application/json" in ct:
                    return resp.status, json.loads(raw.decode("utf-8"))
                return resp.status, raw
        except urllib.error.HTTPError as e:
            raw = e.read()
            try:
                return e.code, json.loads(raw.decode("utf-8"))
            except Exception:
                return e.code, raw.decode("utf-8", errors="ignore")

    def upload_pvf(self, filename: str, content: bytes, note: str):
        boundary = "----AradGateSmokeBoundary7MA4YWxkTrZu0gW"
        parts = []
        parts.append(
            f"--{boundary}\r\n"
            f'Content-Disposition: form-data; name="note"\r\n\r\n'
            f"{note}\r\n".encode("utf-8")
        )
        parts.append(
            f"--{boundary}\r\n"
            f'Content-Disposition: form-data; name="file"; filename="{filename}"\r\n'
            f"Content-Type: application/octet-stream\r\n\r\n".encode("utf-8")
            + content
            + b"\r\n"
        )
        parts.append(f"--{boundary}--\r\n".encode("utf-8"))
        payload = b"".join(parts)
        return self.req(
            "POST",
            "/api/v1/ops/pvf/versions",
            body=payload,
            headers={"Content-Type": f"multipart/form-data; boundary={boundary}"},
        )


def wait_ready(client: Client, timeout: float = 15.0):
    deadline = time.time() + timeout
    while time.time() < deadline:
        try:
            code, data = client.req("GET", "/healthz")
            if code == 200:
                return data
        except Exception:
            pass
        time.sleep(0.25)
    raise RuntimeError("aradgate-server did not become ready in time")


def main():
    server_bin = sys.argv[1] if len(sys.argv) > 1 else "./bin/aradgate-server"
    if not os.path.exists(server_bin):
        raise SystemExit(f"server binary not found: {server_bin}")

    tmp = tempfile.mkdtemp(prefix="aradgate-m1-smoke-")
    proc = None
    try:
        data_dir = os.path.join(tmp, "data")
        game_dir = os.path.join(tmp, "game-data")
        bins_dir = os.path.join(tmp, "client-bins")
        os.makedirs(data_dir, exist_ok=True)
        os.makedirs(game_dir, exist_ok=True)
        os.makedirs(bins_dir, exist_ok=True)

        live_pvf_path = os.path.join(game_dir, "Script.pvf")
        orig_pvf = b"ORIGINAL_LIVE_PVF_CONTENT_0001"
        with open(live_pvf_path, "wb") as f:
            f.write(orig_pvf)

        stub_amd64 = b"MZ\x90\x00STUB_LAUNCHER_AMD64_" + os.urandom(64)
        stub_arm64 = b"MZ\x90\x00STUB_LAUNCHER_ARM64_" + os.urandom(64)
        stub_ijl = b"MZ\x90\x00STUB_IJL15_X86_" + os.urandom(64)
        with open(os.path.join(bins_dir, "aradgate-launcher-windows-amd64.exe"), "wb") as f:
            f.write(stub_amd64)
        with open(os.path.join(bins_dir, "aradgate-launcher-windows-arm64.exe"), "wb") as f:
            f.write(stub_arm64)
        with open(os.path.join(bins_dir, "ijl15-x86.dll"), "wb") as f:
            f.write(stub_ijl)

        port = free_port()
        base_url = f"http://127.0.0.1:{port}"
        env = os.environ.copy()
        env.update(
            {
                "ARADGATE_LISTEN_ADDR": f"127.0.0.1:{port}",
                "ARADGATE_PUBLIC_URL": base_url,
                "ARADGATE_DATA_DIR": data_dir,
                "ARADGATE_CLIENT_BINS_DIR": bins_dir,
                "ARADGATE_GAME_PVF_PATH": live_pvf_path,
                "ARADGATE_DOCKER_HOST": "unix:///tmp/nonexistent-aradgate.sock",
                "ARADGATE_MYSQL_HOST": "127.0.0.1",
                "ARADGATE_MYSQL_PORT": "1",
            }
        )
        proc = subprocess.Popen(
            [server_bin],
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            text=True,
        )

        c = Client(base_url)
        health = wait_ready(c)
        print("[1/9] /healthz OK:", health)

        code, pub = c.req("GET", "/api/v1/public/status")
        assert code == 200 and pub.get("needs_setup") is True, f"unexpected public status: {code} {pub}"
        print("[2/9] /api/v1/public/status OK (needs_setup=true)")

        code, begin = c.req(
            "POST",
            "/api/v1/auth/setup/begin",
            {"username": "admin", "password": "SuperStrongPassword!2026"},
        )
        assert code == 200, f"setup/begin failed: {code} {begin}"
        secret = begin["totp_secret"]
        setup_token = begin["setup_token"]
        assert "otpauth://" in begin["otpauth_uri"]

        code, verified = c.req(
            "POST",
            "/api/v1/auth/setup/verify",
            {"setup_token": setup_token, "totp_code": totp_now(secret)},
        )
        assert code == 200, f"setup/verify failed: {code} {verified}"
        print("[3/9] First-time Admin + TOTP setup verified OK")

        code, me = c.req("GET", "/api/v1/auth/me")
        assert code == 200, f"/auth/me failed: {code} {me}"

        code, _ = c.req("POST", "/api/v1/auth/logout")
        assert code == 200
        code, login_res = c.req(
            "POST",
            "/api/v1/auth/login",
            {
                "username": "admin",
                "password": "SuperStrongPassword!2026",
                "totp_code": totp_now(secret, step_offset=1),
            },
        )
        assert code == 200, f"login with TOTP failed: {code} {login_res}"
        print("[4/9] Admin logout + TOTP login OK")

        cli_anon = Client(base_url)
        code, dev = cli_anon.req(
            "POST",
            "/api/v1/cli-auth/start",
            {"device_name": "smoke-cli", "requested_scopes": ["gm:read", "ops:pvf", "ops:launcher"]},
        )
        assert code == 200, f"cli-auth/start failed: {code} {dev}"
        user_code = dev["user_code"]
        device_code = dev["device_code"]

        code, insp = c.req("GET", f"/api/v1/cli-auth/inspect?code={urllib.parse.quote(user_code)}")
        assert code == 200, f"cli-auth/inspect failed: {code} {insp}"

        code, appr = c.req(
            "POST",
            "/api/v1/cli-auth/approve",
            {
                "user_code": user_code,
                "approve": True,
                "token_name": "smoke-cli-device",
                "scopes": ["gm:read", "ops:pvf", "ops:launcher"],
                "expires_in_days": 30,
            },
        )
        assert code == 200, f"cli-auth/approve failed: {code} {appr}"

        code, polled = cli_anon.req("POST", "/api/v1/cli-auth/poll", {"device_code": device_code})
        assert code == 200 and polled.get("status") == "approved" and polled.get("token"), f"poll failed: {code} {polled}"
        pat = polled["token"]

        code, tok_me = cli_anon.req("GET", "/api/v1/auth/me", headers={"Authorization": f"Bearer {pat}"})
        assert code == 200, f"Bearer /auth/me failed: {code} {tok_me}"
        print("[5/9] CLI Device Flow + Scoped Bearer Token verified OK")

        code, pubkey_pem = cli_anon.req("GET", "/api/v1/gateway/publickey")
        assert code == 200 and b"BEGIN PUBLIC KEY" in pubkey_pem, f"publickey failed: {code}"
        code, rsa_info = c.req("GET", "/api/v1/ops/rsa")
        assert code == 200 and rsa_info.get("fingerprint"), f"ops/rsa failed: {code} {rsa_info}"
        print("[6/9] RSA-2048 keypair & publickey.pem OK")

        pvf_v1 = b"PVF_RELEASE_V1_" + os.urandom(128)
        pvf_v2 = b"PVF_RELEASE_V2_" + os.urandom(128)
        code, up1 = c.upload_pvf("Script.pvf", pvf_v1, "v1 test")
        assert code in (200, 201), f"upload v1 failed: {code} {up1}"
        v1_id = up1.get("id") or up1.get("version", {}).get("id")
        assert v1_id, f"missing v1 id: {up1}"

        code, dep1 = c.req("POST", f"/api/v1/ops/pvf/versions/{v1_id}/deploy", {"restart_channel": False})
        assert code == 200, f"deploy v1 failed: {code} {dep1}"
        assert open(live_pvf_path, "rb").read() == pvf_v1, "live PVF did not update to v1"

        code, up2 = c.upload_pvf("Script.pvf", pvf_v2, "v2 test")
        assert code in (200, 201), f"upload v2 failed: {code} {up2}"
        v2_id = up2.get("id") or up2.get("version", {}).get("id")
        code, dep2 = c.req("POST", f"/api/v1/ops/pvf/versions/{v2_id}/deploy", {"restart_channel": False})
        assert code == 200
        assert open(live_pvf_path, "rb").read() == pvf_v2, "live PVF did not update to v2"

        code, rb = c.req("POST", f"/api/v1/ops/pvf/versions/{v1_id}/rollback", {"restart_channel": False})
        assert code == 200, f"rollback failed: {code} {rb}"
        assert open(live_pvf_path, "rb").read() == pvf_v1, "live PVF did not roll back to v1"
        print("[7/9] PVF upload, backup, atomic deploy & rollback verified OK")

        for arch, expected_bin in [("amd64", stub_amd64), ("arm64", stub_arm64)]:
            code, zip_bytes = c.req(
                "POST",
                "/api/v1/ops/launcher/build",
                {
                    "arch": arch,
                    "server_name": "AradGate Smoke",
                    "gateway_url": base_url,
                    "announcement": "Welcome!",
                    "hot_update_enabled": False,
                    "include_assist": True,
                },
            )
            assert code == 200 and isinstance(zip_bytes, bytes), f"launcher build {arch} failed: {code}"
            with zipfile.ZipFile(io.BytesIO(zip_bytes)) as zf:
                names = zf.namelist()
                assert "aradgate/launcher.json" in names, f"missing aradgate/launcher.json in {names}"
                assert "aradgate/assist_x86.dll" in names, f"missing aradgate/assist_x86.dll in {names}"
                assert "aradgate/aradgate_assist.ini" in names, f"missing aradgate/aradgate_assist.ini in {names}"
                assert "publickey.pem" not in names, f"default build must omit publickey.pem: {names}"
                assert "ijl15.dll" not in names, f"default build must not put ijl15.dll at root: {names}"
                cfg = json.loads(zf.read("aradgate/launcher.json").decode("utf-8"))
                assert cfg["server_name"] == "AradGate Smoke"
                assert cfg["hot_update_enabled"] is False
                exe_names = [n for n in names if n.endswith(".exe")]
                assert len(exe_names) == 1, f"expected 1 exe in {names}"
                assert zf.read(exe_names[0]) == expected_bin, f"PE binary modified for {arch}!"
        code, zip_with_key = c.req(
            "POST",
            "/api/v1/ops/launcher/build",
            {
                "arch": "amd64",
                "server_name": "AradGate Smoke",
                "gateway_url": base_url,
                "hot_update_enabled": False,
                "include_assist": False,
                "include_publickey": True,
            },
        )
        assert code == 200 and isinstance(zip_with_key, bytes), f"launcher build with key failed: {code}"
        with zipfile.ZipFile(io.BytesIO(zip_with_key)) as zf:
            names = zf.namelist()
            assert "publickey.pem" in names, f"missing opt-in publickey.pem in {names}"
            assert zf.read("publickey.pem").strip() == pubkey_pem.strip(), "publickey.pem mismatch!"
        print("[8/9] Launcher ZIP build (amd64 + arm64) clean aradgate/ layout & opt-in publickey.pem verified OK")

        code, logs = c.req("GET", "/api/v1/audit/logs")
        assert code == 200, f"audit logs failed: {code} {logs}"
        items = logs.get("items") or logs.get("logs") or []
        assert len(items) >= 3, f"expected >=3 audit log entries, got {len(items)}"
        print(f"[9/9] Audit logs verified OK ({len(items)} entries recorded)")
        print("\nALL M1 SMOKE CHECKS PASSED!")
    finally:
        if proc is not None:
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
        shutil.rmtree(tmp, ignore_errors=True)


if __name__ == "__main__":
    main()
