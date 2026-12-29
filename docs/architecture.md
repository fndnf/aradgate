# AradGate — Architecture & Protocol Invariants

> **Version**: v1.1  
> **Deployment Guide**: [deployment.md](./deployment.md)  
> **API Contract**: [openapi.yaml](./openapi.yaml) (enforced by `TestAllContractRoutesAreWired`)

This document records **architectural decisions and cross-language wire/binary invariants** that cannot be inferred from a single source file. Route lists, SQLite DDL, and CLI flags live authoritatively in [openapi.yaml](./openapi.yaml), `server/internal/store/sqlite/migrations.go`, and `aradgate --help`.

---

## 1. Core Architectural Decisions

1. **Single API Source of Truth**: Web UI, `aradgate` CLI, Player Launcher, and external tools (e.g. `PvfForge`) all go through `server/internal/api/`. Nothing bypasses the HTTP API to write directly to game MySQL or overwrite live `Script.pvf`.
2. **Decoupled Docker + Dual DB Topology**:
   - **Topology A (Same-Container DB)**: Game channel and MySQL share one container (`dnf70`). `ARADGATE_CHANNEL_RESTART_MODE=exec` restarts only channel processes (e.g. syncing `/data/Script.pvf` → `/home/neople/game/Script.pvf` and running `supervisorctl restart dnf_channel:*`) without interrupting MySQL.
   - **Topology B (External DB)**: Game container and MySQL run separately; `exec` or `restart` mode both apply.
   - Persistent volumes: `/data` (SQLite WAL+FTS5, `master.key`, RSA keys, PVF version archives, encrypted PVF cache, hot-update files), `/game-data` (shared directory containing live `Script.pvf`), `/var/run/docker.sock`.
3. **Zero Runtime PE Modification (Zero AV False Positives)**:
   - Windows x64 (`amd64`) and ARM64 (`arm64`) launchers (`client/launcher/`, Rust Win32) and the Win32 x86 `ijl15.dll` assist/crypto proxy (`client/assist/`, C11) are cross-compiled cleanly during `docker/Dockerfile` build and verified for machine type, 6 IJL exports, `ARADGATE_IJL15_PROXY` marker, and system-DLL-only imports.
   - Runtime ZIP packaging (`server/internal/launcher/`) copies executables byte-for-byte into `<exe_name>` + `aradgate/{launcher.json,aradgate_assist.ini,assist_x86.dll}`, plus `aradgate/background.img` when a custom launcher background is set. `publickey.pem` is omitted by default (launcher fetches & hides it on login), and the launcher automatically backs up the client's original Intel `ijl15.dll` to `ijl15_orig.dll` before installing the proxy.
4. **Authentication & Security Boundaries**:
   - Admin Web sessions require username + Argon2id password + RFC 6238 TOTP (2FA, ±1 step window with replay tracking). Lost authenticators recover exclusively via host-side `aradgate-server reset-totp`.
   - CLI uses RFC-style Device Authorization Flow (`/cli-auth?code=...`) with browser TOTP approval (requiring fresh TOTP step-up if session login is >10 min old) issuing hashed Scoped API Tokens (`ag_pat_...`).
   - CDK redemption (`server/internal/cdk/`) uses atomic SQLite reservation (`status='pending'`) before MySQL delivery; transient delivery failure rolls back code usage, while partial delivery keeps the code spent to prevent double-claiming.

---

## 2. Cross-Language DNF 70 Wire & Binary Protocols

### 2.1 Player Login & RSA-2048 Token (`server/internal/gateway/` ↔ `DNF.exe`)
- Password storage: 32-char lowercase hex MD5 in `d_taiwan.accounts.password`.
- Registration initializes all 9 DNF 70 base tables (`d_taiwan.{accounts,limit_create_character,member_info,member_join_info,member_miles,member_white_account}`, `taiwan_login.member_login`, `taiwan_billing.{cash_cera,cash_cera_point}`) with explicit cleanup on failure (because MyISAM tables ignore SQL rollback).
- Login token payload (46 bytes):
  ```text
  [0..3]   uint32 BE UID
  [4..35]  32 × 0x01
  [36..45] 55 91 45 10 01 04 03 03 01 01
  ```
  Encrypted via raw RSA-2048 PKCS#1 v1.5 block type 1 private-key exponentiation (`m^d mod n`), Base64-encoded on a single line.

### 2.2 Classic `Script.pvf` Container & Item Indexer (`server/internal/pvf/`)
- Header: `guidLen(u32 LE, typically 0x24)` + `guid` + `fileVersion(u32)` + `dirTreeLen(u32)` + `dirTreeCrc32(u32)` + `fileCount(u32)`.
- Directory tree and file blocks are 4-byte aligned and decrypted per `uint32 LE` word with **`ROR32(val ^ 0x81A79011 ^ checksum, 6)`**.
- `stringtable.bin` and binary scripts (magic `0xB0 0xD0`, 5-byte `tag(1B) + val(4B LE)` tokens, including Big5/CP949/GBK & `.str` link resolution) are streamed directly from `/game-data/Script.pvf` into SQLite FTS5 (`pvf_items`, `pvf_items_fts`).

### 2.3 Optional Client PVF Encryption (`server/internal/ops/pvf_crypto.go` ↔ `client/assist/src/pvf_crypto.c`)
- **In-place RFC 8439 ChaCha20** (zero header/size overhead, server live PVF stays plaintext):
  - Key: 32 bytes; Nonce: 12 bytes (encrypted at rest via `auth.Cipher`, delivered in-memory only on `/api/v1/gateway/login` when `pvf_protection == "encrypt"`).
  - For any byte at file offset `pos`: `cipher[pos] = plain[pos] ^ ChaCha20(key, nonce, counter = uint32(pos / 64))[pos % 64]`.
- Launcher passes `ARADGATE_PVF_KEY=<key_hex>:<nonce_hex>` to `DNF.exe` via child process environment only (never written to disk); `ijl15.dll` reads & immediately scrubs it in `DllMain`, hooks `CreateFileA/W` + `ReadFile` + `CloseHandle` via IAT, and auto-detects plaintext (`0x24 0x00 0x00 0x00`) vs encrypted so plaintext PVFs are never corrupted.

### 2.4 Online Write Protection & 61-Byte Bag Codec (`server/internal/gm/`)
- **Three tiers**:
  1. `mail_direct` (mail, batch mail, cera, CDK, events, reads): safe while online.
  2. `require_offline` (character mutations, bag edit/import/clear): checks account online status in `taiwan_login.login_account_3` and rejects with HTTP `409 CHARACTER_ONLINE` (CLI exit code `4`).
  3. `force_online`: requires explicit operator acknowledgement (`force_online: true` / `--force-online --yes`), recorded in audit logs.
- **Character name encoding**: `taiwan_cain.charac_info.charac_name` stores raw UTF-8 bytes in a `latin1` column; queries preserve raw bytes to avoid double-encoding.
- **6-container bag storage**: `equipslot`, `inventory`, `creature` (`taiwan_cain_2nd.inventory`), `cargo` (`charac_inven_expand`), and `account_cargo` (`taiwan_cain.account_cargo`) store a 4-byte uncompressed-length header followed by a `zlib` stream of fixed **61-byte LE slots** (edits patch fields onto preserved raw 61-byte slots so unknown bytes survive losslessly). `creatures` (`creature_items`) and `avatars` (`user_items`) are relational tables addressed by `ui_id`.
- **Mail enchant field**: enchant card IDs are written to `postal.extend_info` (not `add_info`).

### 2.5 Town Bot Wire Protocol (`server/internal/bot/`)
- Client→Server 13-byte header (`flag=0x01 | type(u16) | size(u32) | hash(u32) | index(u16)`) and Server→Client 15-byte header (`flag | type | size | crc32 | hash`), encrypted via DNF's 14-cipher suite keyed by the 334-byte session key from `type=1` login packet.
- Managed bot UIDs/CIDs are tracked in SQLite `bot_registry` so GM online lists and batch mail exclude bots by default (`exclude_bots=true`).

### 2.6 Win32 x86 0725 Assist Safety Guard (`client/assist/src/offsets_0725.h`)
- 0725 `DNF.exe` is 32-bit x86 (runs under WoW64/Prism on x64 and ARM64 Windows), so the assist DLL is always Win32 x86.
- Every gameplay feature validates its target machine-code byte signature before arming; on any non-matching client binary, features stay disarmed and the DLL acts purely as a transparent `ijl15_orig.dll` forwarder.
