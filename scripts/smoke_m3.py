#!/usr/bin/env python3

import base64
import hashlib
import hmac
import http.cookiejar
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
import urllib.request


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


def verify_pe_machine(path: str, expected_machines: set[int]):
    with open(path, "rb") as f:
        dos = f.read(64)
        assert dos[:2] == b"MZ", f"{path}: missing MZ DOS header"
        pe_off = struct.unpack_from("<I", dos, 60)[0]
        f.seek(pe_off)
        sig_hdr = f.read(6)
        assert sig_hdr[:4] == b"PE\x00\x00", f"{path}: missing PE signature"
        machine = struct.unpack_from("<H", sig_hdr, 4)[0]
        assert machine in expected_machines, (
            f"{path}: unexpected PE machine 0x{machine:04x}, expected {[hex(m) for m in expected_machines]}"
        )
        return machine


class Client:
    def __init__(self, base_url: str):
        self.base_url = base_url.rstrip("/")
        self.cj = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.cj))

    def req(self, method: str, path: str, body=None):
        hdrs = {}
        data = None
        if body is not None:
            data = json.dumps(body).encode("utf-8")
            hdrs["Content-Type"] = "application/json"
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


def main():
    server_bin = sys.argv[1] if len(sys.argv) > 1 else "./bin/aradgate-server"
    bins_dir = sys.argv[2] if len(sys.argv) > 2 else ""

    if bins_dir:
        amd64_exe = os.path.join(bins_dir, "aradgate-launcher-windows-amd64.exe")
        arm64_exe = os.path.join(bins_dir, "aradgate-launcher-windows-arm64.exe")
        ijl_dll = os.path.join(bins_dir, "ijl15-x86.dll")
        m1 = verify_pe_machine(amd64_exe, {0x8664})
        m2 = verify_pe_machine(arm64_exe, {0xAA64})
        m3 = verify_pe_machine(ijl_dll, {0x014C})
        raw_dll = open(ijl_dll, "rb").read()
        for sym in (b"ijlGetLibVersion", b"ijlInit", b"ijlFree", b"ijlRead", b"ijlWrite", b"ijlErrorStr"):
            assert sym in raw_dll, f"missing export symbol {sym!r} in {ijl_dll}"
        print(f"[PE] Verified amd64=0x{m1:04x}, arm64=0x{m2:04x}, ijl15-x86=0x{m3:04x} + 6 IJL exports OK")

    tmp = tempfile.mkdtemp(prefix="aradgate-m3-smoke-")
    proc = None
    try:
        data_dir = os.path.join(tmp, "data")
        os.makedirs(data_dir, exist_ok=True)
        port = free_port()
        base_url = f"http://127.0.0.1:{port}"
        env = os.environ.copy()
        env.update(
            {
                "ARADGATE_LISTEN_ADDR": f"127.0.0.1:{port}",
                "ARADGATE_PUBLIC_URL": base_url,
                "ARADGATE_DATA_DIR": data_dir,
                "ARADGATE_MYSQL_HOST": "127.0.0.1",
                "ARADGATE_MYSQL_PORT": "1",
            }
        )
        proc = subprocess.Popen([server_bin], env=env, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True)
        c = Client(base_url)
        for _ in range(60):
            try:
                if c.req("GET", "/healthz")[0] == 200:
                    break
            except Exception:
                pass
            time.sleep(0.25)

        code, begin = c.req("POST", "/api/v1/auth/setup/begin", {"username": "admin", "password": "SuperStrongPassword!2026"})
        assert code == 200
        code, _ = c.req("POST", "/api/v1/auth/setup/verify", {"setup_token": begin["setup_token"], "totp_code": totp_now(begin["totp_secret"])})
        assert code == 200

        code, manifest = c.req("GET", "/api/v1/updates/manifest")
        assert code == 200 and manifest.get("enabled") is False, f"expected disabled manifest: {code} {manifest}"
        print("[1/3] Hot-update manifest defaults to enabled=false OK")

        code, bot_st = c.req("GET", "/api/v1/bot/status")
        assert code == 200, f"bot status failed: {code} {bot_st}"
        print("[2/3] Bot status API OK")

        code, bot_cfg = c.req(
            "PUT",
            "/api/v1/bot/config",
            {
                "enabled": True,
                "auto_online_on_restart": True,
                "channel_host": "127.0.0.1",
                "channel_port": 10011,
                "phrases": ["欢迎来到 AradGate!"],
            },
        )
        assert code == 200, f"bot config failed: {code} {bot_cfg}"
        print("[3/3] Bot config API OK")
        print("\nALL M3 SMOKE CHECKS PASSED!")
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
