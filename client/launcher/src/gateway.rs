use std::fmt;
use std::fs::{self, File, OpenOptions};
use std::io::{self, Read, Write};
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;

use serde::de::DeserializeOwned;
use serde::{Deserialize, Deserializer};
use serde_json::{json, Value};
use sha2::{Digest, Sha256};

use crate::fsutil::{resolve_inside, with_suffix};

const MAX_BODY: usize = 4 * 1024 * 1024;
const PART_SUFFIX: &str = ".aradgate-part";

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Url {
    pub secure: bool,
    pub host: String,
    pub port: u16,
    pub path: String,
}

impl Url {
    pub fn parse(url: &str) -> Option<Self> {
        let (scheme, rest) = url.trim().split_once("://")?;
        let secure = match scheme.to_ascii_lowercase().as_str() {
            "http" => false,
            "https" => true,
            _ => return None,
        };
        let rest = rest.split('#').next()?;
        let split = rest.find(['/', '?']).unwrap_or(rest.len());
        let (authority, path) = rest.split_at(split);

        let host_end = authority.rfind(']').map_or(0, |i| i + 1);
        let (host, port) = match authority[host_end..].find(':') {
            Some(i) => {
                let colon = host_end + i;
                (&authority[..colon], authority[colon + 1..].parse().ok()?)
            }
            None => (authority, if secure { 443 } else { 80 }),
        };
        let bad = |c: char| c.is_whitespace() || c.is_control();
        if host.is_empty() || port == 0 || host.contains(['@', '\\']) || url.trim().contains(bad) {
            return None;
        }
        let path = if path.starts_with('/') {
            path.into()
        } else {
            format!("/{path}")
        };
        Some(Self {
            secure,
            host: host.into(),
            port,
            path,
        })
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct BaseUrl(Url);

impl BaseUrl {
    pub fn parse(url: &str) -> Option<Self> {
        let mut url = Url::parse(url)?;
        if url.path.contains('?') {
            return None;
        }
        url.path.truncate(url.path.trim_end_matches('/').len());
        Some(Self(url))
    }

    fn join(&self, path: &str) -> Url {
        Url {
            path: format!("{}{path}", self.0.path),
            ..self.0.clone()
        }
    }
}

fn encode_segment(segment: &str) -> String {
    let mut out = String::with_capacity(segment.len());
    for byte in segment.bytes() {
        if byte.is_ascii_alphanumeric() || b"-._~".contains(&byte) {
            out.push(byte.into());
        } else {
            out.push_str(&format!("%{byte:02X}"));
        }
    }
    out
}

#[derive(Debug, Clone)]
pub struct HttpRequest {
    pub method: &'static str,
    pub url: Url,
    pub headers: Vec<(&'static str, String)>,
    pub body: Vec<u8>,
}

pub type ChunkSink<'a> = dyn FnMut(u16, &[u8]) -> Result<(), GatewayError> + 'a;

pub trait HttpTransport: Send + Sync {
    fn send(&self, request: &HttpRequest, sink: &mut ChunkSink) -> Result<u16, GatewayError>;
}

#[derive(Debug)]
pub enum GatewayError {
    Unreachable(String),
    Api {
        status: u16,
        code: String,
        message: String,
    },
    InvalidResponse(String),
    Integrity(String),
    Io(String, io::Error),
    Redeem {
        status: u16,
        code: String,
        message: String,
    },
    Cancelled,
}

impl fmt::Display for GatewayError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Unreachable(detail) => {
                write!(f, "无法连接网关，请检查网络或联系服主（{detail}）")
            }
            Self::Api {
                status,
                code,
                message,
            } => {
                let summary = match (code.as_str(), *status) {
                    ("ACCOUNT_NOT_FOUND", _) => "账号不存在",
                    (_, 400 | 422) => "提交的信息不符合要求",
                    (_, 401) => "账号或密码错误",
                    (_, 403) => "账号已被封禁",
                    (_, 404) => "账号或接口不存在",
                    (_, 409) => "账号已存在",
                    (_, 429) => "操作过于频繁，请稍后再试",
                    (_, 500..) => "网关内部错误，请联系服主",
                    _ => "请求失败",
                };
                if message.is_empty() {
                    write!(f, "{summary}（HTTP {status}）")
                } else {
                    write!(f, "{summary}：{message}")
                }
            }
            Self::InvalidResponse(detail) => write!(f, "网关返回了无法识别的数据（{detail}）"),
            Self::Integrity(file) => write!(f, "文件校验失败，请重试：{file}"),
            Self::Io(file, e) => write!(f, "无法读写 {file}：{e}"),
            Self::Redeem {
                status,
                code,
                message,
            } => {
                let known = match code.as_str() {
                    "CDK_NOT_FOUND" => "兑换码不存在",
                    "CDK_DISABLED" => "兑换码暂不可用",
                    "CDK_EXPIRED" => "兑换码已过期",
                    "CDK_REVOKED" => "兑换码已作废",
                    "CDK_EXHAUSTED" => "兑换码已被领完",
                    "CDK_ALREADY_REDEEMED" => "该账号已经领取过此礼包",
                    "CHARACTER_REQUIRED" => "此礼包需要选择收货角色",
                    "CHARACTER_INVALID" => "所选角色不属于该账号，请重新查询角色",
                    "CDK_DELIVERY_FAILED" => "奖励发放失败，兑换码未被使用，请稍后再试",
                    "CDK_DELIVERY_INCOMPLETE" => "奖励只发放了一部分，请联系服主处理",
                    _ => "",
                };
                if !known.is_empty() {
                    return f.write_str(known);
                }
                let summary = match status {
                    404 => "兑换码不存在",
                    409 => "兑换码已被使用或已领完",
                    _ => "兑换码无效、已过期，或需要选择角色",
                };
                if message.is_empty() {
                    write!(f, "{summary}（HTTP {status}）")
                } else {
                    write!(f, "{summary}：{message}")
                }
            }
            Self::Cancelled => write!(f, "已取消"),
        }
    }
}

impl std::error::Error for GatewayError {}

fn io_error(path: &Path) -> impl Fn(io::Error) -> GatewayError + '_ {
    move |e| GatewayError::Io(path.display().to_string(), e)
}

fn api_error(status: u16, body: &[u8]) -> GatewayError {
    #[derive(Deserialize, Default)]
    #[serde(default)]
    struct ErrorResponse {
        code: String,
        message: String,
    }
    let parsed: ErrorResponse = serde_json::from_slice(body).unwrap_or_default();
    GatewayError::Api {
        status,
        code: parsed.code,
        message: parsed.message,
    }
}

fn null_as_default<'de, D, T>(d: D) -> Result<T, D::Error>
where
    D: Deserializer<'de>,
    T: Deserialize<'de> + Default,
{
    Ok(Option::deserialize(d)?.unwrap_or_default())
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct GatewayConfig {
    #[serde(deserialize_with = "null_as_default")]
    pub server_name: String,
    #[serde(deserialize_with = "null_as_default")]
    pub announcement: String,
    #[serde(deserialize_with = "null_as_default")]
    pub channels: Vec<Value>,
    #[serde(deserialize_with = "null_as_default")]
    pub pvf_protection: String,
    #[serde(deserialize_with = "null_as_default")]
    pub pvf_expected_sha256: String,
    #[serde(deserialize_with = "null_as_default")]
    pub pvf_expected_size: u64,
    #[serde(deserialize_with = "null_as_default")]
    pub cdk_enabled: bool,
    #[serde(deserialize_with = "null_as_default")]
    pub game_host: String,
    pub background_sha256: Option<String>,
}

impl GatewayConfig {
    pub fn channel_names(&self) -> Vec<&str> {
        self.channels
            .iter()
            .filter_map(|c| c.as_str().or_else(|| c.get("name")?.as_str()))
            .collect()
    }
}

#[derive(Deserialize)]
struct LoginResponse {
    rsa_token: String,
    // Untyped, as serde's error messages would quote the key.
    #[serde(default)]
    pvf_crypto: Value,
}

#[derive(Debug, PartialEq, Eq)]
pub struct Login {
    pub token: String,
    pub pvf_key: Option<PvfKey>,
}

#[derive(PartialEq, Eq)]
pub struct PvfKey(String);

impl PvfKey {
    fn from_json(value: &Value) -> Option<Self> {
        let hex = |name: &str, len: usize| {
            let text = value.get(name)?.as_str()?;
            (text.len() == len && text.bytes().all(|b| b.is_ascii_hexdigit())).then_some(text)
        };
        if value.get("alg")?.as_str()? != "chacha20-rfc8439" {
            return None;
        }
        Some(Self(format!(
            "{}:{}",
            hex("key_hex", 64)?,
            hex("nonce_hex", 24)?
        )))
    }

    pub fn expose(&self) -> &str {
        &self.0
    }
}

impl fmt::Debug for PvfKey {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        f.write_str("PvfKey(<secret>)")
    }
}

impl Drop for PvfKey {
    fn drop(&mut self) {
        let mut bytes = std::mem::take(&mut self.0).into_bytes();
        bytes.fill(0);
        std::hint::black_box(&bytes);
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Deserialize)]
pub struct PlayerCharacter {
    pub charac_no: u32,
    #[serde(default, deserialize_with = "null_as_default")]
    pub charac_name: String,
    #[serde(default, deserialize_with = "null_as_default")]
    pub level: u32,
    #[serde(default, deserialize_with = "null_as_default")]
    pub job_name: String,
}

impl PlayerCharacter {
    pub fn label(&self) -> String {
        let label = format!("{}　Lv.{} {}", self.charac_name, self.level, self.job_name);
        label.trim_end().into()
    }
}

#[derive(Deserialize)]
struct CharactersResponse {
    #[serde(deserialize_with = "null_as_default")]
    characters: Vec<PlayerCharacter>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct CdkReward {
    #[serde(deserialize_with = "null_as_default")]
    pub gold: u64,
    #[serde(deserialize_with = "null_as_default")]
    pub cera: u64,
    #[serde(deserialize_with = "null_as_default")]
    pub cera_point: u64,
    #[serde(deserialize_with = "null_as_default")]
    pub items: Vec<Value>,
}

#[derive(Debug, Clone, Default, PartialEq, Deserialize)]
#[serde(default)]
pub struct RedeemResult {
    #[serde(deserialize_with = "null_as_default")]
    pub batch_name: String,
    #[serde(deserialize_with = "null_as_default")]
    pub reward_summary: String,
    #[serde(deserialize_with = "null_as_default")]
    pub delivered_mail_count: u64,
    #[serde(deserialize_with = "null_as_default")]
    pub delivered_cera: u64,
    #[serde(deserialize_with = "null_as_default")]
    pub delivered_cera_point: u64,
    #[serde(deserialize_with = "null_as_default")]
    pub charac_name: String,
    #[serde(deserialize_with = "null_as_default")]
    pub reward: CdkReward,
}

impl RedeemResult {
    pub fn message(&self) -> String {
        let mut lines = vec!["兑换成功！".to_owned(), String::new()];
        if !self.batch_name.is_empty() {
            lines.push(format!("礼包：{}", self.batch_name));
        }
        if !self.reward_summary.is_empty() {
            lines.push(format!("奖励：{}", self.reward_summary));
        } else {
            if self.reward.gold > 0 {
                lines.push(format!("金币：+{}", self.reward.gold));
            }
            if !self.reward.items.is_empty() {
                lines.push(format!("物品：{} 种", self.reward.items.len()));
            }
        }
        for (name, delivered, configured) in [
            ("点券", self.delivered_cera, self.reward.cera),
            ("代币券", self.delivered_cera_point, self.reward.cera_point),
        ] {
            let amount = delivered.max(configured);
            if amount > 0 {
                lines.push(format!("{name}：+{amount}"));
            }
        }
        if self.delivered_mail_count > 0 || self.reward.gold > 0 || !self.reward.items.is_empty() {
            let receiver = match self.charac_name.as_str() {
                "" => String::new(),
                name => format!("角色“{name}”的"),
            };
            lines.push(format!("\n奖励已发送到{receiver}邮箱，请在游戏内查收。"));
        }
        lines.join("\n").trim_end().into()
    }
}

#[derive(Debug, Clone, Default, Deserialize)]
#[serde(default)]
pub struct UpdateManifest {
    pub enabled: bool,
    #[serde(deserialize_with = "null_as_default")]
    pub files: Vec<UpdateFile>,
}

#[derive(Debug, Clone, Deserialize)]
#[serde(try_from = "UpdateFilePayload")]
pub struct UpdateFile {
    pub path: String,
    pub size: u64,
    pub sha256: String,
    pub url: Option<String>,
}

#[derive(Deserialize)]
struct UpdateFilePayload {
    #[serde(alias = "name", alias = "filename")]
    path: String,
    // The server sends both; serde rejects that as a duplicate if one is an alias.
    size: Option<u64>,
    size_bytes: Option<u64>,
    sha256: String,
    #[serde(default, alias = "download_url")]
    url: Option<String>,
}

impl TryFrom<UpdateFilePayload> for UpdateFile {
    type Error = &'static str;

    fn try_from(file: UpdateFilePayload) -> Result<Self, Self::Error> {
        let size = match (file.size, file.size_bytes) {
            (Some(a), Some(b)) if a != b => return Err("size and size_bytes differ"),
            (a, b) => a.or(b).ok_or("missing field `size`")?,
        };
        Ok(Self {
            path: file.path,
            size,
            sha256: file.sha256,
            url: file.url,
        })
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum UpdatePhase {
    Checking,
    Downloading,
}

#[derive(Debug, Clone)]
pub struct UpdateProgress {
    pub phase: UpdatePhase,
    pub file: String,
    pub done: u64,
    pub total: u64,
}

#[derive(Clone)]
pub struct GatewayClient {
    base: BaseUrl,
    transport: Arc<dyn HttpTransport>,
}

impl GatewayClient {
    pub fn new(base: BaseUrl, transport: Arc<dyn HttpTransport>) -> Self {
        Self { base, transport }
    }

    pub fn config(&self) -> Result<GatewayConfig, GatewayError> {
        parse_json(&self.get("/api/v1/gateway/config")?)
    }

    pub fn public_key(&self) -> Result<String, GatewayError> {
        let body = self.get("/api/v1/gateway/publickey")?;
        String::from_utf8(body)
            .ok()
            .filter(|pem| is_public_key_pem(pem))
            .ok_or_else(|| GatewayError::InvalidResponse("publickey.pem".into()))
    }

    pub fn background(&self, sha256: &str) -> Result<Vec<u8>, GatewayError> {
        let data = self.get("/api/v1/gateway/background")?;
        if sha256_hex(&data).eq_ignore_ascii_case(sha256) {
            Ok(data)
        } else {
            Err(GatewayError::Integrity("background".into()))
        }
    }

    pub fn login(&self, username: &str, password: &str) -> Result<Login, GatewayError> {
        let body = self.post(
            "/api/v1/gateway/login",
            &json!({ "username": username, "password": password }),
        )?;
        let response: LoginResponse = parse_json(&body)?;
        let pvf_key = match &response.pvf_crypto {
            Value::Null => None,
            value => Some(
                PvfKey::from_json(value)
                    .ok_or_else(|| GatewayError::InvalidResponse("pvf_crypto".into()))?,
            ),
        };
        Ok(Login {
            token: response.rsa_token,
            pvf_key,
        })
    }

    pub fn characters(
        &self,
        username: &str,
        password: &str,
    ) -> Result<Vec<PlayerCharacter>, GatewayError> {
        let body = self.post(
            "/api/v1/gateway/characters",
            &json!({ "username": username, "password": password }),
        )?;
        parse_json::<CharactersResponse>(&body).map(|r| r.characters)
    }

    pub fn redeem_cdk(
        &self,
        username: &str,
        password: &str,
        charac_no: Option<u32>,
        code: &str,
    ) -> Result<RedeemResult, GatewayError> {
        let mut payload = json!({
            "username": username,
            "password": password,
            "code": code.trim(),
        });
        if let Some(charac_no) = charac_no {
            payload["charac_no"] = charac_no.into();
        }
        let body = self
            .post("/api/v1/gateway/cdk/redeem", &payload)
            .map_err(|e| match e {
                GatewayError::Api {
                    status,
                    code,
                    message,
                } if matches!(status, 400 | 404 | 409 | 422) || code.starts_with("CDK_") => {
                    GatewayError::Redeem {
                        status,
                        code,
                        message,
                    }
                }
                e => e,
            })?;
        parse_json(&body)
    }

    pub fn register(&self, username: &str, password: &str, qq: &str) -> Result<(), GatewayError> {
        let mut payload = json!({ "username": username, "password": password });
        if !qq.is_empty() {
            payload["qq"] = qq.into();
        }
        self.post("/api/v1/gateway/register", &payload).map(drop)
    }

    pub fn change_password(
        &self,
        username: &str,
        old_password: &str,
        new_password: &str,
    ) -> Result<(), GatewayError> {
        let payload = json!({
            "username": username,
            "old_password": old_password,
            "new_password": new_password,
        });
        self.post("/api/v1/gateway/password", &payload).map(drop)
    }

    fn update_manifest(&self) -> Result<UpdateManifest, GatewayError> {
        parse_json(&self.get("/api/v1/updates/manifest")?)
    }

    fn get(&self, path: &str) -> Result<Vec<u8>, GatewayError> {
        self.fetch(HttpRequest {
            method: "GET",
            url: self.base.join(path),
            headers: vec![],
            body: vec![],
        })
    }

    fn post(&self, path: &str, payload: &Value) -> Result<Vec<u8>, GatewayError> {
        self.fetch(HttpRequest {
            method: "POST",
            url: self.base.join(path),
            headers: vec![("Content-Type", "application/json".into())],
            body: payload.to_string().into_bytes(),
        })
    }

    fn fetch(&self, request: HttpRequest) -> Result<Vec<u8>, GatewayError> {
        let mut body = Vec::new();
        let status = self.transport.send(&request, &mut |_, chunk| {
            if body.len() + chunk.len() > MAX_BODY {
                return Err(GatewayError::InvalidResponse("响应过大".into()));
            }
            body.extend_from_slice(chunk);
            Ok(())
        })?;
        match status {
            200..=299 => Ok(body),
            _ => Err(api_error(status, &body)),
        }
    }

    pub fn hot_update(
        &self,
        enabled: bool,
        dir: &Path,
        cancel: &AtomicBool,
        progress: &mut dyn FnMut(UpdateProgress),
    ) -> Result<Option<usize>, GatewayError> {
        if !enabled {
            return Ok(None);
        }
        let manifest = self.update_manifest()?;
        check_cancelled(cancel)?;
        if !manifest.enabled {
            return Ok(None);
        }
        self.apply_update(&manifest, dir, cancel, progress)
            .map(Some)
    }

    fn apply_update(
        &self,
        manifest: &UpdateManifest,
        dir: &Path,
        cancel: &AtomicBool,
        progress: &mut dyn FnMut(UpdateProgress),
    ) -> Result<usize, GatewayError> {
        let mut files = Vec::with_capacity(manifest.files.len());
        for file in &manifest.files {
            let dest = resolve_inside(dir, &file.path)
                .ok_or_else(|| GatewayError::InvalidResponse(format!("非法路径 {}", file.path)))?;
            files.push((file, dest));
        }

        let mut outdated = Vec::new();
        let total = files.iter().map(|(f, _)| f.size).sum();
        let mut done = 0;
        for (file, dest) in files {
            let mut report = |bytes| {
                progress(UpdateProgress {
                    phase: UpdatePhase::Checking,
                    file: file.path.clone(),
                    done: done + bytes,
                    total,
                })
            };
            report(0);
            if !matches_manifest(file, &dest, cancel, &mut report)? {
                outdated.push((file, dest));
            }
            done += file.size;
        }

        let total = outdated.iter().map(|(f, _)| f.size).sum();
        let mut done = 0;
        let mut ready = Vec::new();
        for (file, dest) in &outdated {
            let part = self.download(file, dest, cancel, &mut |bytes| {
                progress(UpdateProgress {
                    phase: UpdatePhase::Downloading,
                    file: file.path.clone(),
                    done: done + bytes,
                    total,
                })
            })?;
            ready.push((part, dest));
            done += file.size;
        }

        check_cancelled(cancel)?;
        for (part, dest) in &ready {
            fs::rename(part, dest).map_err(io_error(dest))?;
        }
        Ok(ready.len())
    }

    fn download(
        &self,
        file: &UpdateFile,
        dest: &Path,
        cancel: &AtomicBool,
        progress: &mut dyn FnMut(u64),
    ) -> Result<PathBuf, GatewayError> {
        if let Some(parent) = dest.parent() {
            fs::create_dir_all(parent).map_err(io_error(parent))?;
        }
        let part = with_suffix(dest, PART_SUFFIX);
        let resumable = fs::metadata(&part).map_or(0, |m| m.len());

        if resumable > 0 && resumable <= file.size {
            match self.download_attempt(file, &part, true, cancel, progress) {
                Err(GatewayError::Integrity(_) | GatewayError::Api { status: 416, .. }) => {}
                other => return other.map(|()| part),
            }
        }
        let result = self.download_attempt(file, &part, false, cancel, progress);
        if matches!(result, Err(GatewayError::Integrity(_))) {
            let _ = fs::remove_file(&part);
        }
        result.map(|()| part)
    }

    fn download_attempt(
        &self,
        file: &UpdateFile,
        part: &Path,
        resume: bool,
        cancel: &AtomicBool,
        progress: &mut dyn FnMut(u64),
    ) -> Result<(), GatewayError> {
        let mut state = PartialFile::open(part, resume, cancel)?;
        progress(state.written);

        if state.written < file.size || !resume {
            let mut headers = vec![];
            if state.written > 0 {
                headers.push(("Range", format!("bytes={}-", state.written)));
            }
            let request = HttpRequest {
                method: "GET",
                url: self.file_url(file)?,
                headers,
                body: vec![],
            };

            let mut error_body = Vec::new();
            let mut restarted = false;
            let status = self.transport.send(&request, &mut |status, chunk| {
                check_cancelled(cancel)?;
                match status {
                    206 => {}
                    200 => {
                        if state.written > 0 && !restarted {
                            state = PartialFile::open(part, false, cancel)?;
                        }
                        restarted = true;
                    }
                    _ => {
                        if error_body.len() + chunk.len() <= MAX_BODY {
                            error_body.extend_from_slice(chunk);
                        }
                        return Ok(());
                    }
                }
                if state.written + chunk.len() as u64 > file.size {
                    return Err(GatewayError::Integrity(file.path.clone()));
                }
                state.append(chunk)?;
                progress(state.written);
                Ok(())
            })?;
            if !matches!(status, 200 | 206) {
                return Err(api_error(status, &error_body));
            }
        }

        if state.finish()?.eq_ignore_ascii_case(file.sha256.trim()) {
            Ok(())
        } else {
            Err(GatewayError::Integrity(file.path.clone()))
        }
    }

    fn file_url(&self, file: &UpdateFile) -> Result<Url, GatewayError> {
        match file.url.as_deref().filter(|u| !u.is_empty()) {
            None => {
                let name = encode_segment(&file.path.replace('\\', "/"));
                Ok(self.base.join(&format!("/api/v1/updates/files/{name}")))
            }
            Some(path) if path.starts_with('/') => Ok(self.base.join(path)),
            Some(url) => Url::parse(url)
                .ok_or_else(|| GatewayError::InvalidResponse(format!("非法下载地址 {url}"))),
        }
    }
}

struct PartialFile {
    path: PathBuf,
    file: File,
    hasher: Sha256,
    written: u64,
}

impl PartialFile {
    fn open(path: &Path, resume: bool, cancel: &AtomicBool) -> Result<Self, GatewayError> {
        let mut hasher = Sha256::new();
        let mut written = 0;
        if resume {
            written = hash_into(path, &mut hasher, cancel, &mut |_| {})?;
        }
        let file = OpenOptions::new()
            .create(true)
            .write(true)
            .append(resume)
            .truncate(!resume)
            .open(path)
            .map_err(io_error(path))?;
        Ok(Self {
            path: path.into(),
            file,
            hasher,
            written,
        })
    }

    fn append(&mut self, chunk: &[u8]) -> Result<(), GatewayError> {
        self.file.write_all(chunk).map_err(io_error(&self.path))?;
        self.hasher.update(chunk);
        self.written += chunk.len() as u64;
        Ok(())
    }

    fn finish(self) -> Result<String, GatewayError> {
        self.file.sync_all().map_err(io_error(&self.path))?;
        Ok(hex(&self.hasher.finalize()))
    }
}

fn check_cancelled(cancel: &AtomicBool) -> Result<(), GatewayError> {
    if cancel.load(Ordering::Relaxed) {
        Err(GatewayError::Cancelled)
    } else {
        Ok(())
    }
}

fn matches_manifest(
    file: &UpdateFile,
    path: &Path,
    cancel: &AtomicBool,
    progress: &mut dyn FnMut(u64),
) -> Result<bool, GatewayError> {
    if !fs::metadata(path).is_ok_and(|m| m.is_file() && m.len() == file.size) {
        return Ok(false);
    }
    let mut hasher = Sha256::new();
    hash_into(path, &mut hasher, cancel, progress)?;
    Ok(hex(&hasher.finalize()).eq_ignore_ascii_case(file.sha256.trim()))
}

fn hash_into(
    path: &Path,
    hasher: &mut Sha256,
    cancel: &AtomicBool,
    progress: &mut dyn FnMut(u64),
) -> Result<u64, GatewayError> {
    let mut file = File::open(path).map_err(io_error(path))?;
    let mut buffer = vec![0; 1024 * 1024];
    let mut total = 0;
    loop {
        check_cancelled(cancel)?;
        let n = file.read(&mut buffer).map_err(io_error(path))?;
        if n == 0 {
            return Ok(total);
        }
        hasher.update(&buffer[..n]);
        total += n as u64;
        progress(total);
    }
}

pub fn sha256_file(path: &Path) -> Result<String, GatewayError> {
    let mut hasher = Sha256::new();
    hash_into(path, &mut hasher, &AtomicBool::new(false), &mut |_| {})?;
    Ok(hex(&hasher.finalize()))
}

pub fn sha256_hex(data: &[u8]) -> String {
    hex(&Sha256::digest(data))
}

fn hex(bytes: &[u8]) -> String {
    bytes.iter().map(|b| format!("{b:02x}")).collect()
}

pub fn is_public_key_pem(text: &str) -> bool {
    let text = text.trim();
    text.starts_with("-----BEGIN PUBLIC KEY-----") && text.ends_with("-----END PUBLIC KEY-----")
}

fn parse_json<T: DeserializeOwned>(body: &[u8]) -> Result<T, GatewayError> {
    serde_json::from_slice(body).map_err(|e| GatewayError::InvalidResponse(e.to_string()))
}

#[cfg(test)]
pub mod mock {
    use super::*;
    use std::collections::VecDeque;
    use std::sync::Mutex;

    pub enum Reply {
        Status(u16, Vec<u8>),
        File(Vec<u8>),
        Truncated(Vec<u8>, usize),
        Offline,
    }

    #[derive(Default)]
    pub struct MockTransport {
        replies: Mutex<VecDeque<Reply>>,
        pub requests: Mutex<Vec<HttpRequest>>,
    }

    impl MockTransport {
        pub fn client(replies: Vec<Reply>) -> (GatewayClient, Arc<Self>) {
            let mock = Arc::new(Self {
                replies: Mutex::new(replies.into()),
                ..Default::default()
            });
            let base = BaseUrl::parse("http://gate.example.com:8080/").unwrap();
            (GatewayClient::new(base, mock.clone()), mock)
        }

        pub fn request_count(&self) -> usize {
            self.requests.lock().unwrap().len()
        }
    }

    impl HttpTransport for MockTransport {
        fn send(&self, request: &HttpRequest, sink: &mut ChunkSink) -> Result<u16, GatewayError> {
            self.requests.lock().unwrap().push(request.clone());
            let reply = self
                .replies
                .lock()
                .unwrap()
                .pop_front()
                .expect("unexpected request");
            let (status, body, drops) = match reply {
                Reply::Offline => return Err(GatewayError::Unreachable("offline".into())),
                Reply::Status(status, body) => (status, body, false),
                Reply::Truncated(body, n) => (200, body[..n].to_vec(), true),
                Reply::File(body) => {
                    let range = request.headers.iter().find(|(k, _)| *k == "Range");
                    match range {
                        None => (200, body, false),
                        Some((_, v)) => {
                            let start: usize = v
                                .trim_start_matches("bytes=")
                                .trim_end_matches('-')
                                .parse()
                                .unwrap();
                            (206, body[start..].to_vec(), false)
                        }
                    }
                }
            };
            for chunk in body.chunks(4) {
                sink(status, chunk)?;
            }
            if drops {
                return Err(GatewayError::Unreachable("connection reset".into()));
            }
            Ok(status)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::mock::{MockTransport, Reply};
    use super::*;
    use crate::fsutil::testdir::TestDir;

    const PEM: &str = "-----BEGIN PUBLIC KEY-----\nMIIB\n-----END PUBLIC KEY-----\n";

    fn ok(body: &str) -> Reply {
        Reply::Status(200, body.into())
    }

    fn update_file(path: &str, content: &[u8]) -> UpdateFile {
        UpdateFile {
            path: path.into(),
            size: content.len() as u64,
            sha256: sha256_hex(content),
            url: None,
        }
    }

    fn manifest(files: Vec<UpdateFile>) -> UpdateManifest {
        UpdateManifest {
            enabled: true,
            files,
        }
    }

    fn apply(
        client: &GatewayClient,
        files: Vec<UpdateFile>,
        dir: &TestDir,
    ) -> Result<usize, GatewayError> {
        client.apply_update(
            &manifest(files),
            dir.path(),
            &AtomicBool::new(false),
            &mut |_| {},
        )
    }

    #[test]
    fn parses_urls() {
        let url = |s: &str| Url::parse(s).map(|u| (u.secure, u.host, u.port, u.path));
        let some = |s, h: &str, p, path: &str| Some((s, h.to_string(), p, path.to_string()));
        assert_eq!(url("http://a.b"), some(false, "a.b", 80, "/"));
        assert_eq!(url("HTTPS://a.b/x?y=1#z"), some(true, "a.b", 443, "/x?y=1"));
        assert_eq!(url("http://a:8080?q"), some(false, "a", 8080, "/?q"));
        assert_eq!(url("http://[::1]:81/x"), some(false, "[::1]", 81, "/x"));
        assert_eq!(url("http://[::1]"), some(false, "[::1]", 80, "/"));
        for bad in [
            "",
            "a.b",
            "ftp://a",
            "http://",
            "http://a:0",
            "http://a:x",
            "http://u@h/",
            "http://a b/",
            "http://:80",
            "http://a:99999",
        ] {
            assert_eq!(url(bad), None, "{bad:?}");
        }
    }

    #[test]
    fn joins_base_with_and_without_prefix() {
        let join = |base: &str| BaseUrl::parse(base).unwrap().join("/api/x").path;
        assert_eq!(join("http://a"), "/api/x");
        assert_eq!(join("http://a/"), "/api/x");
        assert_eq!(join("http://a/gate/"), "/gate/api/x");
        assert!(BaseUrl::parse("http://a/?x=1").is_none());
    }

    #[test]
    fn login_sends_contract_payload_and_returns_token() {
        let (client, mock) =
            MockTransport::client(vec![ok(r#"{"uid":18000001,"rsa_token":"QUJD"}"#)]);
        let login = client.login("玩家", "p\"w").unwrap();
        assert_eq!((login.token.as_str(), login.pvf_key), ("QUJD", None));

        let requests = mock.requests.lock().unwrap();
        assert_eq!(requests[0].method, "POST");
        assert_eq!(requests[0].url.path, "/api/v1/gateway/login");
        assert_eq!(requests[0].url.port, 8080);
        let body: Value = serde_json::from_slice(&requests[0].body).unwrap();
        assert_eq!(body, json!({ "username": "玩家", "password": "p\"w" }));
        assert_eq!(
            requests[0].headers,
            [("Content-Type", "application/json".to_string())]
        );
    }

    #[test]
    fn login_with_pvf_key() {
        let key = "0123456789abcdefABCDEF".repeat(3)[..64].to_owned();
        let nonce = "00112233445566778899aabb";
        let login = |crypto: String| {
            let body = format!(r#"{{"rsa_token":"QUJD","pvf_crypto":{crypto}}}"#);
            MockTransport::client(vec![ok(&body)]).0.login("u", "p")
        };
        let crypto = |alg: &str, key: &str, nonce: &str| {
            json!({ "alg": alg, "key_hex": key, "nonce_hex": nonce }).to_string()
        };
        const ALG: &str = "chacha20-rfc8439";

        let result = login(crypto(ALG, &key, nonce)).unwrap();
        let debug = format!("{result:?}");
        assert!(
            !debug.contains(&key[..8]) && !debug.contains(nonce),
            "{debug}"
        );
        assert_eq!(result.pvf_key.unwrap().expose(), format!("{key}:{nonce}"));
        assert_eq!(login("null".into()).unwrap().pvf_key, None);

        for bad in [
            crypto("chacha20", &key, nonce),
            crypto(ALG, &key[1..], nonce),
            crypto(ALG, &format!("{key}0"), nonce),
            crypto(ALG, &format!("{}g", &key[1..]), nonce),
            crypto(ALG, &key, &nonce[1..]),
            crypto(ALG, &key, ""),
            json!({ "alg": ALG, "key_hex": key }).to_string(),
            json!({ "alg": ALG, "key_hex": 1, "nonce_hex": nonce }).to_string(),
            json!(key).to_string(),
            "{}".into(),
        ] {
            let error = login(bad).unwrap_err();
            assert!(matches!(error, GatewayError::InvalidResponse(_)));
            assert!(!error.to_string().contains(&key[1..9]), "{error}");
        }
    }

    #[test]
    fn characters_for_cdk() {
        let (client, mock) = MockTransport::client(vec![
            ok(r#"{"uid":1,"username":"u","characters":[
                {"charac_no":7,"charac_name":"剑圣","level":70,"job_name":"鬼剑士","job":0},
                {"charac_no":8,"charac_name":"b","level":1,"job_name":null}]}"#),
            ok(r#"{"uid":1,"username":"u","characters":null}"#),
            Reply::Status(401, vec![]),
            ok("[]"),
        ]);
        let list = client.characters("u", "p").unwrap();
        assert_eq!((list[0].charac_no, list[1].charac_no), (7, 8));
        assert_eq!(list[0].label(), "剑圣　Lv.70 鬼剑士");
        assert_eq!(list[1].label(), "b　Lv.1");
        assert!(client.characters("u", "p").unwrap().is_empty());
        let error = client.characters("u", "p").unwrap_err();
        assert!(error.to_string().starts_with("账号或密码错误"));
        assert!(client.characters("u", "p").is_err());

        let requests = mock.requests.lock().unwrap();
        assert_eq!(requests[0].method, "POST");
        assert_eq!(requests[0].url.path, "/api/v1/gateway/characters");
        let body: Value = serde_json::from_slice(&requests[0].body).unwrap();
        assert_eq!(body, json!({ "username": "u", "password": "p" }));
    }

    #[test]
    fn redeems_cdk() {
        let (client, mock) = MockTransport::client(vec![
            ok(
                r#"{"batch_name":"新手礼包","reward_summary":"金币 x100","delivered_mail_count":2,
                "delivered_cera":500,"delivered_cera_point":30,"extra":1}"#,
            ),
            ok(r#"{"batch_name":"点券","reward_summary":null,"delivered_cera":10}"#),
            ok(
                r#"{"ok":true,"batch_name":"全","charac_no":7,"charac_name":"剑圣","reward":{
                "mail_title":"t","gold":9,"cera":5,"cera_point":6,
                "items":[{"kind":"basic","item_id":1},{"kind":"basic","item_id":2}]}}"#,
            ),
        ]);
        let result = client
            .redeem_cdk("u", "p", Some(7), " AG-1234\r\n")
            .unwrap();
        assert_eq!(
            result.message(),
            "兑换成功！\n\n礼包：新手礼包\n奖励：金币 x100\n点券：+500\n代币券：+30\n\n\
             奖励已发送到邮箱，请在游戏内查收。"
        );
        let result = client.redeem_cdk("u", "p", None, "AG").unwrap();
        assert_eq!(result.message(), "兑换成功！\n\n礼包：点券\n点券：+10");
        assert_eq!(RedeemResult::default().message(), "兑换成功！");
        let result = client.redeem_cdk("u", "p", Some(7), "AG").unwrap();
        assert_eq!(
            result.message(),
            "兑换成功！\n\n礼包：全\n金币：+9\n物品：2 种\n点券：+5\n代币券：+6\n\n\
             奖励已发送到角色“剑圣”的邮箱，请在游戏内查收。"
        );

        let requests = mock.requests.lock().unwrap();
        assert_eq!(requests[0].url.path, "/api/v1/gateway/cdk/redeem");
        let body = |i: usize| serde_json::from_slice::<Value>(&requests[i].body).unwrap();
        assert_eq!(
            body(0),
            json!({ "username": "u", "password": "p", "charac_no": 7, "code": "AG-1234" })
        );
        assert_eq!(
            body(1),
            json!({ "username": "u", "password": "p", "code": "AG" })
        );
    }

    #[test]
    fn cdk_errors_do_not_talk_about_accounts() {
        let message = |status, body: &str| {
            let (client, _) = MockTransport::client(vec![Reply::Status(status, body.into())]);
            let error = client.redeem_cdk("u", "p", None, "x").unwrap_err();
            error.to_string()
        };
        assert_eq!(
            message(409, r#"{"code":"X","message":"已领取"}"#),
            "兑换码已被使用或已领完：已领取"
        );
        assert_eq!(message(404, ""), "兑换码不存在（HTTP 404）");
        let coded = |status, code: &str| {
            message(
                status,
                &format!(r#"{{"code":"{code}","message":"english"}}"#),
            )
        };
        assert_eq!(coded(400, "CDK_EXPIRED"), "兑换码已过期");
        assert_eq!(coded(400, "CHARACTER_REQUIRED"), "此礼包需要选择收货角色");
        assert!(coded(503, "CDK_DELIVERY_FAILED").contains("兑换码未被使用"));
        assert!(coded(500, "CDK_DELIVERY_INCOMPLETE").contains("联系服主"));
        assert!(coded(500, "INTERNAL").contains("网关内部错误"));
        assert!(message(400, "").contains("需要选择角色"));
        assert!(message(401, "").contains("账号或密码错误"));
        assert!(message(403, "").contains("封禁"));
        assert!(message(429, "").contains("过于频繁"));
    }

    #[test]
    fn config_pvf_and_cdk_fields() {
        let sha256 = "ab".repeat(32);
        let (client, _) = MockTransport::client(vec![
            ok(&format!(
                r#"{{"server_name":"S","pvf_protection":"verify","pvf_expected_sha256":"{sha256}",
                    "pvf_expected_size":123456789012,"cdk_enabled":true}}"#
            )),
            ok(
                r#"{"server_name":"S","pvf_protection":null,"pvf_expected_sha256":null,
                "pvf_expected_size":null,"cdk_enabled":null}"#,
            ),
            ok(r#"{"server_name":"S"}"#),
        ]);
        let config = client.config().unwrap();
        assert_eq!(config.pvf_protection, "verify");
        assert_eq!(config.pvf_expected_sha256, sha256);
        assert_eq!(config.pvf_expected_size, 123_456_789_012);
        assert!(config.cdk_enabled);
        let old = client.config().unwrap();
        assert_eq!(old, client.config().unwrap());
        assert!(old.pvf_protection.is_empty() && old.pvf_expected_size == 0 && !old.cdk_enabled);
    }

    #[test]
    fn register_and_password_payloads() {
        let (client, mock) = MockTransport::client(vec![
            Reply::Status(201, b"{}".to_vec()),
            Reply::Status(201, vec![]),
            ok("{}"),
        ]);
        client.register("u", "p", "").unwrap();
        client.register("u", "p", "10001").unwrap();
        client.change_password("u", "old", "new").unwrap();

        let requests = mock.requests.lock().unwrap();
        let body = |i: usize| serde_json::from_slice::<Value>(&requests[i].body).unwrap();
        assert_eq!(body(0), json!({ "username": "u", "password": "p" }));
        assert_eq!(
            body(1),
            json!({ "username": "u", "password": "p", "qq": "10001" })
        );
        assert_eq!(
            body(2),
            json!({ "username": "u", "old_password": "old", "new_password": "new" })
        );
        assert_eq!(requests[2].url.path, "/api/v1/gateway/password");
    }

    #[test]
    fn errors_are_clear() {
        let message = |reply| {
            let (client, _) = MockTransport::client(vec![reply]);
            client.login("u", "p").unwrap_err().to_string()
        };
        let api = |status, body: &str| message(Reply::Status(status, body.into()));
        assert_eq!(
            api(401, r#"{"code":"X","message":"bad"}"#),
            "账号或密码错误：bad"
        );
        assert_eq!(api(403, ""), "账号已被封禁（HTTP 403）");
        assert_eq!(
            api(404, r#"{"code":"ACCOUNT_NOT_FOUND","message":""}"#),
            "账号不存在（HTTP 404）"
        );
        assert_eq!(api(409, "<html>"), "账号已存在（HTTP 409）");
        assert!(api(502, "").contains("网关内部错误"));
        assert!(api(200, "<html>").contains("无法识别"));
        assert!(message(Reply::Offline).contains("无法连接网关"));
    }

    #[test]
    fn config_tolerates_nulls_and_channel_shapes() {
        let (client, _) = MockTransport::client(vec![
            ok(r#"{"server_name":"S","announcement":"hi","channels":[{"name":"一区"},"二区",3]}"#),
            ok(r#"{"announcement":null,"channels":null,"game_host":null,"extra":{}}"#),
            ok(r#"{"game_host":"game.example.com"}"#),
        ]);
        let config = client.config().unwrap();
        assert_eq!(
            (config.server_name.as_str(), config.announcement.as_str()),
            ("S", "hi")
        );
        assert_eq!(config.channel_names(), ["一区", "二区"]);
        assert_eq!(client.config().unwrap(), GatewayConfig::default());
        assert_eq!(client.config().unwrap().game_host, "game.example.com");
    }

    #[test]
    fn public_key_must_be_pem() {
        let (client, _) = MockTransport::client(vec![ok(PEM), ok("<html></html>")]);
        assert_eq!(client.public_key().unwrap(), PEM);
        assert!(matches!(
            client.public_key(),
            Err(GatewayError::InvalidResponse(_))
        ));
    }

    #[test]
    fn oversized_response_is_rejected() {
        let (client, _) = MockTransport::client(vec![Reply::Status(200, vec![b' '; MAX_BODY + 1])]);
        assert!(matches!(
            client.config(),
            Err(GatewayError::InvalidResponse(_))
        ));
    }

    #[test]
    fn manifest_shapes() {
        let (client, _) = MockTransport::client(vec![
            ok(r#"{"enabled":false}"#),
            ok(r#"{"enabled":true,"version":3,"files":[
                {"path":"Script.pvf","size":3,"sha256":"AA","url":"/dl/x"},
                {"filename":"b","size":0,"sha256":"BB","download_url":"https://cdn.example.com/b"},
                {"name":"dir/a b","size_bytes":1,"sha256":"CC"}]}"#),
            ok(r#"{"enabled":true,"files":null}"#),
        ]);
        assert!(!client.update_manifest().unwrap().enabled);
        let m = client.update_manifest().unwrap();
        let urls: Vec<_> = m
            .files
            .iter()
            .map(|f| client.file_url(f).unwrap())
            .collect();
        assert_eq!(
            (urls[0].host.as_str(), urls[0].path.as_str()),
            ("gate.example.com", "/dl/x")
        );
        assert_eq!(
            (urls[1].host.as_str(), urls[1].secure),
            ("cdn.example.com", true)
        );
        assert_eq!(urls[2].path, "/api/v1/updates/files/dir%2Fa%20b");
        assert!(client.update_manifest().unwrap().files.is_empty());
    }

    #[test]
    fn manifest_size_fields() {
        let parse = |sizes: &str| {
            serde_json::from_str::<UpdateFile>(&format!(r#"{{"name":"a",{sizes}"sha256":"AA"}}"#))
                .map(|f| f.size)
        };
        assert_eq!(parse(r#""size":7,"#).unwrap(), 7);
        assert_eq!(parse(r#""size_bytes":7,"#).unwrap(), 7);
        assert_eq!(parse(r#""size":7,"size_bytes":7,"#).unwrap(), 7);
        assert!(parse(r#""size":7,"size_bytes":8,"#).is_err());
        assert!(parse("").is_err());
    }

    #[test]
    fn disabled_hot_update_makes_no_request() {
        let dir = TestDir::new();
        let (client, mock) = MockTransport::client(vec![]);
        let result = client.hot_update(false, dir.path(), &AtomicBool::new(false), &mut |_| {
            panic!("progress without an update")
        });
        assert_eq!(result.unwrap(), None);
        assert_eq!(mock.request_count(), 0);
        assert_eq!(fs::read_dir(dir.path()).unwrap().count(), 0);
    }

    #[test]
    fn enabled_hot_update_follows_the_server() {
        let dir = TestDir::new();
        let run = |replies, cancelled| {
            let (client, mock) = MockTransport::client(replies);
            let cancel = AtomicBool::new(cancelled);
            let result = client.hot_update(true, dir.path(), &cancel, &mut |_| {});
            (result, mock.request_count())
        };
        let sha256 = sha256_hex(b"patch");
        let manifest = format!(
            r#"{{"enabled":true,"version":"1","files":[{{"name":"a.npk","size":5,
                "size_bytes":5,"sha256":"{sha256}","url":"/api/v1/updates/files/a.npk"}}]}}"#
        );

        let (result, requests) = run(vec![ok(r#"{"enabled":false,"files":[]}"#)], false);
        assert_eq!((result.unwrap(), requests), (None, 1));
        let (result, requests) = run(vec![ok(&manifest)], true);
        assert!(matches!(result, Err(GatewayError::Cancelled)));
        assert_eq!(requests, 1);
        let (result, requests) = run(vec![ok(&manifest), Reply::File(b"patch".to_vec())], false);
        assert_eq!((result.unwrap(), requests), (Some(1), 2));
        assert_eq!(fs::read(dir.path().join("a.npk")).unwrap(), b"patch");
        let (result, requests) = run(vec![ok(&manifest)], false);
        assert_eq!((result.unwrap(), requests), (Some(0), 1));
    }

    #[test]
    fn update_downloads_only_outdated_files() {
        let dir = TestDir::new();
        fs::write(dir.path().join("same.txt"), b"same").unwrap();
        fs::write(dir.path().join("Script.pvf"), b"old").unwrap();
        let (client, mock) = MockTransport::client(vec![
            Reply::File(b"new content".to_vec()),
            Reply::File(b"nested".to_vec()),
            Reply::File(vec![]),
        ]);
        let mut seen = Vec::new();
        let files = vec![
            update_file("same.txt", b"same"),
            update_file("Script.pvf", b"new content"),
            update_file("sub/n.txt", b"nested"),
            update_file("empty.txt", b""),
        ];
        let changed = client
            .apply_update(
                &manifest(files),
                dir.path(),
                &AtomicBool::new(false),
                &mut |p| {
                    assert!(p.done <= p.total);
                    seen.push((p.phase, p.done, p.total));
                },
            )
            .unwrap();
        assert_eq!(changed, 3);
        assert_eq!(mock.request_count(), 3);
        assert_eq!(
            fs::read(dir.path().join("Script.pvf")).unwrap(),
            b"new content"
        );
        assert_eq!(fs::read(dir.path().join("sub/n.txt")).unwrap(), b"nested");
        assert_eq!(fs::read(dir.path().join("empty.txt")).unwrap(), b"");
        assert_eq!(seen.last(), Some(&(UpdatePhase::Downloading, 17, 17)));
        assert_eq!(
            fs::read_dir(dir.path()).unwrap().count(),
            4,
            "no partial files remain"
        );
    }

    #[test]
    fn interrupted_download_resumes() {
        let dir = TestDir::new();
        let content = b"0123456789abcdef";
        let (client, mock) = MockTransport::client(vec![
            Reply::Truncated(content.to_vec(), 8),
            Reply::File(content.to_vec()),
        ]);
        let file = update_file("a.bin", content);
        assert!(matches!(
            apply(&client, vec![file.clone()], &dir),
            Err(GatewayError::Unreachable(_))
        ));
        assert!(!dir.path().join("a.bin").exists());
        assert_eq!(apply(&client, vec![file], &dir).unwrap(), 1);
        assert_eq!(fs::read(dir.path().join("a.bin")).unwrap(), content);
        let requests = mock.requests.lock().unwrap();
        assert_eq!(requests[1].headers, [("Range", "bytes=8-".to_string())]);
    }

    #[test]
    fn resume_restarts_when_server_ignores_range() {
        let dir = TestDir::new();
        fs::write(dir.path().join("a.bin.aradgate-part"), b"0123").unwrap();
        let (client, _) = MockTransport::client(vec![ok("0123456789")]);
        assert_eq!(
            apply(&client, vec![update_file("a.bin", b"0123456789")], &dir).unwrap(),
            1
        );
        assert_eq!(fs::read(dir.path().join("a.bin")).unwrap(), b"0123456789");
    }

    #[test]
    fn stale_partial_file_is_discarded() {
        let content = b"0123456789";
        for (partial, replies) in [
            (
                &b"XXXX"[..],
                vec![Reply::File(content.to_vec()), Reply::File(content.to_vec())],
            ),
            (
                b"XXXX",
                vec![Reply::Status(416, vec![]), Reply::File(content.to_vec())],
            ),
            (b"XXXXXXXXXX", vec![Reply::File(content.to_vec())]),
            (b"longer than the file", vec![Reply::File(content.to_vec())]),
            (content, vec![]),
        ] {
            let dir = TestDir::new();
            fs::write(dir.path().join("a.bin.aradgate-part"), partial).unwrap();
            let expected = replies.len();
            let (client, mock) = MockTransport::client(replies);
            assert_eq!(
                apply(&client, vec![update_file("a.bin", content)], &dir).unwrap(),
                1
            );
            assert_eq!(mock.request_count(), expected);
            assert_eq!(fs::read(dir.path().join("a.bin")).unwrap(), content);
        }
    }

    #[test]
    fn corrupt_download_never_replaces_anything() {
        let dir = TestDir::new();
        fs::write(dir.path().join("first.txt"), b"old").unwrap();
        fs::write(dir.path().join("Script.pvf"), b"old").unwrap();
        for bad in [&b"evil"[..], b"evil and too long", b"x"] {
            let (client, _) = MockTransport::client(vec![
                Reply::File(b"new1".to_vec()),
                Reply::File(bad.to_vec()),
            ]);
            let files = vec![
                update_file("first.txt", b"new1"),
                update_file("Script.pvf", b"good"),
            ];
            let result = apply(&client, files, &dir);
            assert!(
                matches!(result, Err(GatewayError::Integrity(_))),
                "{result:?}"
            );
            assert_eq!(fs::read(dir.path().join("first.txt")).unwrap(), b"old");
            assert_eq!(fs::read(dir.path().join("Script.pvf")).unwrap(), b"old");
            assert!(!dir.path().join("Script.pvf.aradgate-part").exists());
            fs::remove_file(dir.path().join("first.txt.aradgate-part")).unwrap();
        }
    }

    #[test]
    fn cancel_keeps_partial_file_and_original() {
        let dir = TestDir::new();
        fs::write(dir.path().join("a.bin"), b"old").unwrap();
        let content = b"0123456789abcdef";
        let (client, _) = MockTransport::client(vec![Reply::File(content.to_vec())]);
        let cancel = AtomicBool::new(false);
        let result = client.apply_update(
            &manifest(vec![update_file("a.bin", content)]),
            dir.path(),
            &cancel,
            &mut |p| {
                if p.phase == UpdatePhase::Downloading && p.done >= 8 {
                    cancel.store(true, Ordering::Relaxed);
                }
            },
        );
        assert!(matches!(result, Err(GatewayError::Cancelled)));
        assert_eq!(fs::read(dir.path().join("a.bin")).unwrap(), b"old");
        assert_eq!(
            fs::read(dir.path().join("a.bin.aradgate-part")).unwrap(),
            &content[..8]
        );
    }

    #[test]
    fn unsafe_manifest_paths_are_rejected_before_any_download() {
        let dir = TestDir::new();
        for path in ["../evil.dll", "C:\\Windows\\x.dll", "/abs", "a/../../b"] {
            let (client, mock) = MockTransport::client(vec![]);
            let files = vec![update_file("ok.txt", b"ok"), update_file(path, b"x")];
            assert!(matches!(
                apply(&client, files, &dir),
                Err(GatewayError::InvalidResponse(_))
            ));
            assert_eq!(mock.request_count(), 0);
        }
    }

    #[test]
    fn missing_file_reports_api_error() {
        let dir = TestDir::new();
        let (client, _) = MockTransport::client(vec![Reply::Status(404, vec![])]);
        let result = apply(&client, vec![update_file("a", b"abc")], &dir);
        assert!(matches!(result, Err(GatewayError::Api { status: 404, .. })));
    }
}
