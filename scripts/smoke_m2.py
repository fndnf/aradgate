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
import urllib.parse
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


def rol32(v: int, bits: int) -> int:
    v &= 0xFFFFFFFF
    return ((v << bits) | (v >> (32 - bits))) & 0xFFFFFFFF


def encrypt_pvf_block(data: bytes, checksum: int) -> bytes:
    pad_len = (len(data) + 3) & ~3
    padded = data + b"\x00" * (pad_len - len(data))
    out = bytearray(pad_len)
    for i in range(0, pad_len, 4):
        val = struct.unpack_from("<I", padded, i)[0]
        enc = rol32(val, 6) ^ checksum ^ 0x81A79011
        struct.pack_into("<I", out, i, enc & 0xFFFFFFFF)
    return bytes(out)


def build_synthetic_pvf(path: str):
    strings = [
        b"[name]",
        b"[rarity]",
        b"[minimum level]",
        b"sword/test_sword.equ",
        "无影剑-艾雷诺".encode("utf-8"),
    ]
    # stringtable.bin stores offsets relative to the end of its uint32 count field.
    offsets = []
    cur = 4 * (len(strings) + 1)
    blob = bytearray()
    for s in strings:
        offsets.append(cur)
        blob.extend(s)
        cur += len(s)
    offsets.append(cur)
    st_bytes = bytearray(struct.pack("<I", len(strings)))
    for off in offsets:
        st_bytes.extend(struct.pack("<I", off))
    st_bytes.extend(blob)

    # PVF script: 0xB0 0xD0, then (type, int32) tokens; 2 = int, 5 = tag, 7 = string.
    lst_bytes = bytes([0xB0, 0xD0]) + struct.pack("<BI", 0x02, 10001) + struct.pack("<BI", 0x07, 3)

    equ_bytes = (
        bytes([0xB0, 0xD0])
        + struct.pack("<BI", 0x05, 0)
        + struct.pack("<BI", 0x07, 4)
        + struct.pack("<BI", 0x05, 1)
        + struct.pack("<BI", 0x02, 4)
        + struct.pack("<BI", 0x05, 2)
        + struct.pack("<BI", 0x02, 50)
    )

    files = [
        ("stringtable.bin", bytes(st_bytes), 0x11223344),
        ("equipment/equipment.lst", lst_bytes, 0x22334455),
        ("equipment/sword/test_sword.equ", equ_bytes, 0x33445566),
    ]

    tree = bytearray()
    data_area = bytearray()
    for fname, content, csum in files:
        fb = fname.encode("ascii")
        enc_body = encrypt_pvf_block(content, csum)
        offset = len(data_area)
        data_area.extend(enc_body)
        tree.extend(struct.pack("<II", 0, len(fb)))
        tree.extend(fb)
        tree.extend(struct.pack("<III", len(content), csum, offset))

    tree_pad = (len(tree) + 3) & ~3
    tree.extend(b"\x00" * (tree_pad - len(tree)))
    tree_csum = 0x55667788
    enc_tree = encrypt_pvf_block(bytes(tree), tree_csum)

    guid = b"fa08bf71-4395-6a4b-a3e3-2617c9fee116"
    header = struct.pack("<I", len(guid)) + guid + struct.pack("<IIII", 48984, len(enc_tree), tree_csum, len(files))
    with open(path, "wb") as f:
        f.write(header)
        f.write(enc_tree)
        f.write(data_area)


class Client:
    def __init__(self, base_url: str):
        self.base_url = base_url.rstrip("/")
        self.cj = http.cookiejar.CookieJar()
        self.opener = urllib.request.build_opener(urllib.request.HTTPCookieProcessor(self.cj))

    def req(self, method: str, path: str, body=None, headers=None):
        hdrs = dict(headers or {})
        data = None
        if body is not None:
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


def main():
    server_bin = sys.argv[1] if len(sys.argv) > 1 else "./bin/aradgate-server"
    cli_bin = sys.argv[2] if len(sys.argv) > 2 else "./bin/aradgate"
    tmp = tempfile.mkdtemp(prefix="aradgate-m2-smoke-")
    proc = None
    try:
        data_dir = os.path.join(tmp, "data")
        game_dir = os.path.join(tmp, "game-data")
        os.makedirs(data_dir, exist_ok=True)
        os.makedirs(game_dir, exist_ok=True)
        pvf_path = os.path.join(game_dir, "Script.pvf")
        build_synthetic_pvf(pvf_path)

        port = free_port()
        base_url = f"http://127.0.0.1:{port}"
        env = os.environ.copy()
        env.update(
            {
                "ARADGATE_LISTEN_ADDR": f"127.0.0.1:{port}",
                "ARADGATE_PUBLIC_URL": base_url,
                "ARADGATE_DATA_DIR": data_dir,
                "ARADGATE_GAME_PVF_PATH": pvf_path,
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

        anon = Client(base_url)
        code, dev = anon.req("POST", "/api/v1/cli-auth/start", {"device_name": "m2-cli", "requested_scopes": ["gm:read", "gm:write", "ops:pvf"]})
        assert code == 200
        code, _ = c.req("POST", "/api/v1/cli-auth/approve", {"user_code": dev["user_code"], "approve": True, "token_name": "m2-cli", "scopes": ["gm:read", "gm:write", "ops:pvf"], "expires_in_days": 7})
        assert code == 200
        code, polled = anon.req("POST", "/api/v1/cli-auth/poll", {"device_code": dev["device_code"]})
        assert code == 200 and polled.get("token")
        pat = polled["token"]

        cli_env_noauth = os.environ.copy()
        cli_env_noauth["HOME"] = tmp
        cli_env_noauth.pop("ARADGATE_URL", None)
        cli_env_noauth.pop("ARADGATE_TOKEN", None)
        res = subprocess.run([cli_bin, "status", "--json"], env=cli_env_noauth, capture_output=True, text=True)
        assert res.returncode == 3, f"expected exit code 3 when unauthenticated, got {res.returncode}: {res.stdout} {res.stderr}"
        print("[1/5] CLI unauthenticated exit code 3 OK")

        cli_env = cli_env_noauth.copy()
        cli_env["ARADGATE_URL"] = base_url
        cli_env["ARADGATE_TOKEN"] = pat
        res = subprocess.run([cli_bin, "status", "--json"], env=cli_env, capture_output=True, text=True)
        assert res.returncode == 0, f"CLI status failed: {res.returncode} {res.stdout} {res.stderr}"
        print("[2/5] CLI authenticated status --json OK")

        code, idx_start = c.req("POST", "/api/v1/gm/items/index", {})
        assert code in (200, 202), f"items/index failed: {code} {idx_start}"
        for _ in range(40):
            code, st = c.req("GET", "/api/v1/gm/items/index")
            if code == 200 and st.get("status") in ("done", "completed", "idle"):
                if st.get("total", 0) > 0 or st.get("indexed", 0) > 0 or st.get("status") in ("done", "completed"):
                    break
            time.sleep(0.2)

        res = subprocess.run([cli_bin, "item", "search", "10001", "--json"], env=cli_env, capture_output=True, text=True)
        assert res.returncode == 0 and "10001" in res.stdout, f"CLI item search failed: {res.returncode} {res.stdout} {res.stderr}"
        print("[3/5] Local Script.pvf indexing + CLI item search --json OK")

        code, _ = c.req("PUT", "/api/v1/gm/cera/ratio", {"cera_per_unit": 1000, "cera_point_per_unit": 100})
        assert code == 200
        code, presets = c.req("GET", "/api/v1/gm/events/presets")
        assert code == 200
        print("[4/5] Cera ratio & Event presets API OK")

        code, exported = c.req("GET", "/api/v1/audit/logs/export")
        assert code == 200
        print("[5/5] Audit log export OK")
        print("\nALL M2 SMOKE CHECKS PASSED!")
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
