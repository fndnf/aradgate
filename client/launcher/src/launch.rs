use std::fmt;
use std::fs;
use std::io::{self, Read};
use std::path::{Path, PathBuf};

use crate::assist_ini::{AssistConfig, Switch, ASSIST_FILE};
use crate::assist_install;
use crate::config::{data_dir, LauncherConfig};
use crate::fsutil::{resolve_inside, write_atomic};
use crate::gateway::{
    is_public_key_pem, sha256_file, GatewayClient, GatewayConfig, GatewayError, Login, PvfKey,
};

pub const PUBLIC_KEY_FILE: &str = "publickey.pem";
pub const PVF_FILE: &str = "Script.pvf";

const PVF_KEY_ENV: &str = "ARADGATE_PVF_KEY";
const ASSIST_ENV: &str = "ARADGATE_ASSIST";
const GAME_HOST_ENV: &str = "ARADGATE_GAME_HOST";
const ORIGINAL_GAME_HOST: &str = "start.dnf.tw";

#[derive(Debug)]
pub enum LaunchError {
    InvalidToken,
    GameNotFound(String),
    PublicKey(GatewayError),
    WritePublicKey(io::Error),
    Settings(GatewayError),
    PvfMissing,
    PvfMismatch,
    ReadPvf(GatewayError),
    PvfKeyMissing,
    PvfModuleMissing,
    Assist(io::Error),
    AssistSettings(io::Error),
    NeedsAdministrator,
    Start(io::Error),
}

impl fmt::Display for LaunchError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::InvalidToken => write!(f, "网关返回的登录凭证无效，请联系服主"),
            Self::GameNotFound(name) => {
                write!(f, "未找到 {name}，请将登录器放到游戏客户端目录中运行")
            }
            Self::PublicKey(e) => write!(f, "缺少 {PUBLIC_KEY_FILE} 且下载失败：{e}"),
            Self::WritePublicKey(e) => write!(f, "无法写入 {PUBLIC_KEY_FILE}：{e}"),
            Self::Settings(e) => write!(f, "无法获取网关配置：{e}"),
            Self::PvfMissing => write!(
                f,
                "未找到 {PVF_FILE}，请点击“检查更新”或联系服主获取最新客户端文件"
            ),
            Self::PvfMismatch => write!(
                f,
                "本地 {PVF_FILE} 校验不一致，请点击“检查更新”或联系服主获取最新客户端文件"
            ),
            Self::ReadPvf(e) => write!(f, "无法校验 {PVF_FILE}：{e}"),
            Self::PvfKeyMissing => {
                write!(f, "本地 {PVF_FILE} 已加密，但网关没有提供密钥，请联系服主")
            }
            Self::PvfModuleMissing => write!(
                f,
                "本地 {PVF_FILE} 已加密，但缺少解密组件，请重新下载并完整解压登录器压缩包"
            ),
            Self::Assist(e) => write!(
                f,
                "无法安装 {}，请先关闭正在运行的游戏：{e}",
                assist_install::PROXY_DLL
            ),
            Self::AssistSettings(e) => write!(f, "无法更新 {ASSIST_FILE}：{e}"),
            Self::NeedsAdministrator => write!(
                f,
                "游戏需要管理员权限，请右键点击登录器，选择“以管理员身份运行”后重新登录"
            ),
            Self::Start(e) => write!(f, "启动游戏失败：{e}"),
        }
    }
}

impl std::error::Error for LaunchError {}

#[derive(Debug, PartialEq, Eq)]
pub struct LaunchPlan {
    pub executable: PathBuf,
    pub token: String,
    pub working_dir: PathBuf,
    pub pvf_key: Option<PvfKey>,
    pub assist_enabled: bool,
    pub game_host: String,
}

impl LaunchPlan {
    pub fn command_line(&self) -> String {
        format!("\"{}\" {}", self.executable.display(), self.token)
    }

    pub fn environment(&self) -> [(&'static str, Option<&str>); 3] {
        [
            (PVF_KEY_ENV, self.pvf_key.as_ref().map(PvfKey::expose)),
            (ASSIST_ENV, (!self.assist_enabled).then_some("off")),
            (
                GAME_HOST_ENV,
                (!self.game_host.is_empty()).then_some(self.game_host.as_str()),
            ),
        ]
    }

    // A game elevated through UAC gets a fresh environment and only sees the INI file.
    #[cfg_attr(not(windows), allow(dead_code))]
    fn persist_for_elevation(&self) -> io::Result<()> {
        if !assist_install::is_installed(&self.working_dir) {
            return Ok(());
        }
        update_assist_ini(&data_dir(&self.working_dir), |ini| {
            ini.game_host.clone_from(&self.game_host);
            if !self.assist_enabled {
                ini.set(Switch::Enabled, false);
            }
        })
    }
}

fn update_assist_ini(dir: &Path, change: impl FnOnce(&mut AssistConfig)) -> io::Result<()> {
    let current = AssistConfig::load(dir)?;
    let mut next = current.clone();
    change(&mut next);
    if next == current {
        return Ok(());
    }
    next.save(dir)
}

// Same rules as aradgate_host_valid() in the assist module.
fn is_valid_game_host(host: &str) -> bool {
    let is_label = |label: &str| {
        (1..=63).contains(&label.len())
            && label
                .bytes()
                .all(|b| b.is_ascii_alphanumeric() || b == b'-')
            && !label.starts_with('-')
            && !label.ends_with('-')
    };
    let is_numeric = host
        .rsplit('.')
        .next()
        .is_some_and(|label| label.bytes().all(|b| b.is_ascii_digit()));
    host.len() <= 253
        && host.split('.').all(is_label)
        && (!is_numeric || host.parse::<std::net::Ipv4Addr>().is_ok())
        && !host.eq_ignore_ascii_case(ORIGINAL_GAME_HOST)
}

fn effective_game_host(gateway: &GatewayConfig, config: &LauncherConfig) -> String {
    [&gateway.game_host, &config.game_host]
        .into_iter()
        .map(|host| host.trim())
        .map(|host| host.strip_suffix('.').unwrap_or(host))
        .find(|host| !host.is_empty())
        .filter(|host| is_valid_game_host(host))
        .unwrap_or_default()
        .to_owned()
}

// CreateProcessW expects UTF-16 `NAME=value\0...\0\0`, sorted by name.
#[cfg_attr(not(windows), allow(dead_code))]
fn environment_block(
    inherited: impl Iterator<Item = (Vec<u16>, Vec<u16>)>,
    changes: &[(&str, Option<&str>)],
) -> Vec<u16> {
    let upper = |name: &[u16]| -> Vec<u16> {
        let ascii_upper = |c: &u16| u8::try_from(*c).map_or(*c, |b| b.to_ascii_uppercase().into());
        name.iter().map(ascii_upper).collect()
    };
    let utf16 = |text: &str| -> Vec<u16> { text.encode_utf16().collect() };

    let mut variables: Vec<_> = inherited
        .filter(|(name, _)| !changes.iter().any(|(n, _)| upper(name) == utf16(n)))
        .collect();
    for (name, value) in changes {
        if let Some(value) = value {
            variables.push((utf16(name), utf16(value)));
        }
    }
    variables.sort_by_cached_key(|(name, _)| upper(name));

    let len: usize = variables.iter().map(|(n, v)| n.len() + v.len() + 2).sum();
    // A growing Vec would free buffers that still contain the key.
    let mut block = Vec::with_capacity(len + 2);
    for (name, value) in &mut variables {
        block.extend_from_slice(name);
        block.push(u16::from(b'='));
        block.extend_from_slice(value);
        block.push(0);
        erase(value);
    }
    if block.is_empty() {
        block.push(0);
    }
    block.push(0);
    block
}

#[cfg_attr(not(windows), allow(dead_code))]
fn erase(data: &mut [u16]) {
    data.fill(0);
    std::hint::black_box(data);
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum PvfProtection {
    None,
    Verify,
    Encrypt,
}

impl PvfProtection {
    pub fn effective(gateway: &GatewayConfig, config: &LauncherConfig) -> Self {
        let mode = match gateway.pvf_protection.trim() {
            "" => config.pvf_protection.trim(),
            mode => mode,
        };
        match mode.to_ascii_lowercase().as_str() {
            "verify" => Self::Verify,
            "encrypt" => Self::Encrypt,
            _ => Self::None,
        }
    }
}

fn verify_pvf(path: &Path, expected: &GatewayConfig) -> Result<(), LaunchError> {
    let size = match fs::metadata(path) {
        Ok(m) if m.is_file() => m.len(),
        _ => return Err(LaunchError::PvfMissing),
    };
    if expected.pvf_expected_size > 0 && size != expected.pvf_expected_size {
        return Err(LaunchError::PvfMismatch);
    }
    let sha256 = expected.pvf_expected_sha256.trim();
    if !sha256.is_empty() {
        let actual = sha256_file(path).map_err(LaunchError::ReadPvf)?;
        if !actual.eq_ignore_ascii_case(sha256) {
            return Err(LaunchError::PvfMismatch);
        }
    }
    Ok(())
}

// A plaintext PVF starts with the length of its GUID text: 36, little endian.
fn is_plain_pvf(path: &Path) -> bool {
    let mut header = [0; 4];
    fs::File::open(path)
        .and_then(|mut file| file.read_exact(&mut header))
        .is_ok_and(|()| header == [0x24, 0, 0, 0])
}

fn prepare_pvf(
    gateway: &GatewayConfig,
    config: &LauncherConfig,
    path: &Path,
    key: Option<PvfKey>,
) -> Result<(bool, Option<PvfKey>), LaunchError> {
    let protection = match key {
        Some(_) => PvfProtection::Encrypt,
        None => PvfProtection::effective(gateway, config),
    };
    match protection {
        PvfProtection::None => Ok((false, None)),
        PvfProtection::Verify => verify_pvf(path, gateway).map(|()| (false, None)),
        PvfProtection::Encrypt => {
            verify_pvf(path, gateway)?;
            if is_plain_pvf(path) {
                Ok((true, None))
            } else {
                key.map(|key| (true, Some(key)))
                    .ok_or(LaunchError::PvfKeyMissing)
            }
        }
    }
}

pub fn normalize_token(raw: &str) -> Option<String> {
    let token: String = raw.chars().filter(|c| !c.is_ascii_whitespace()).collect();
    let body = token.trim_end_matches('=');
    let valid = !body.is_empty()
        && token.len() % 4 == 0
        && token.len() - body.len() <= 2
        && body
            .bytes()
            .all(|b| b.is_ascii_alphanumeric() || b == b'+' || b == b'/');
    valid.then_some(token)
}

// DNF.exe rejects every token if publickey.pem is left over from an older server key.
pub fn ensure_public_key(client: &GatewayClient, dir: &Path) -> Result<(), LaunchError> {
    let path = dir.join(PUBLIC_KEY_FILE);
    let local = fs::read_to_string(&path)
        .ok()
        .filter(|pem| is_public_key_pem(pem));
    let same_key = |a: &str, b: &str| a.split_whitespace().eq(b.split_whitespace());

    match (client.public_key(), local) {
        (Ok(remote), Some(local)) if same_key(&remote, &local) => {}
        (Ok(remote), _) => {
            write_atomic(&path, remote.as_bytes()).map_err(LaunchError::WritePublicKey)?
        }
        (Err(_), Some(_)) => {}
        (Err(e), None) => return Err(LaunchError::PublicKey(e)),
    }
    hide_file(&path);
    Ok(())
}

#[cfg(windows)]
fn hide_file(path: &Path) {
    use windows_sys::Win32::Storage::FileSystem::{
        GetFileAttributesW, SetFileAttributesW, FILE_ATTRIBUTE_HIDDEN, INVALID_FILE_ATTRIBUTES,
    };
    let path = crate::wide::wide(path);
    unsafe {
        let attributes = GetFileAttributesW(path.as_ptr());
        if attributes != INVALID_FILE_ATTRIBUTES && attributes & FILE_ATTRIBUTE_HIDDEN == 0 {
            SetFileAttributesW(path.as_ptr(), attributes | FILE_ATTRIBUTE_HIDDEN);
        }
    }
}

#[cfg(not(windows))]
fn hide_file(_path: &Path) {}

pub fn find_game(config: &LauncherConfig, dir: &Path) -> Result<PathBuf, LaunchError> {
    resolve_inside(dir, &config.dnf_executable)
        .filter(|path| path.is_file())
        .ok_or_else(|| LaunchError::GameNotFound(config.dnf_executable.clone()))
}

pub fn prepare(
    client: &GatewayClient,
    config: &LauncherConfig,
    dir: &Path,
    login: Login,
) -> Result<LaunchPlan, LaunchError> {
    let token = normalize_token(&login.token).ok_or(LaunchError::InvalidToken)?;
    let executable = find_game(config, dir)?;
    let gateway = client.config().map_err(LaunchError::Settings)?;
    let (encrypted_mode, pvf_key) =
        prepare_pvf(&gateway, config, &dir.join(PVF_FILE), login.pvf_key)?;
    ensure_public_key(client, dir)?;

    let data = data_dir(dir);
    let game_host = effective_game_host(&gateway, config);
    let needed = config.assist_enabled || encrypted_mode || !game_host.is_empty();
    if let Err(e) = assist_install::sync(dir, &data, needed) {
        // Windows locks the DLL while a game is running. An outdated or unneeded one must not
        // keep a second client from starting.
        if needed && !assist_install::is_installed(dir) {
            return Err(LaunchError::Assist(e));
        }
    }
    if pvf_key.is_some() && !assist_install::is_installed(dir) {
        return Err(LaunchError::PvfModuleMissing);
    }
    if let Err(e) = update_assist_ini(&data, |ini| ini.game_host.clone_from(&game_host)) {
        // The environment overrides the file, but cannot override a stale host with none.
        if game_host.is_empty() {
            return Err(LaunchError::AssistSettings(e));
        }
    }
    Ok(LaunchPlan {
        executable,
        token,
        working_dir: dir.to_path_buf(),
        pvf_key,
        assist_enabled: config.assist_enabled,
        game_host,
    })
}

#[cfg(windows)]
pub fn start(plan: &LaunchPlan) -> Result<(), LaunchError> {
    use std::mem::{size_of, zeroed};
    use std::os::windows::ffi::OsStrExt;
    use std::ptr::null;
    use windows_sys::Win32::Foundation::{CloseHandle, ERROR_ELEVATION_REQUIRED};
    use windows_sys::Win32::System::Threading::{
        CreateProcessW, CREATE_UNICODE_ENVIRONMENT, PROCESS_INFORMATION, STARTUPINFOW,
    };
    use windows_sys::Win32::UI::Shell::{
        ShellExecuteExW, SEE_MASK_FLAG_NO_UI, SEE_MASK_NOASYNC, SHELLEXECUTEINFOW,
    };
    use windows_sys::Win32::UI::WindowsAndMessaging::SW_SHOWNORMAL;

    use crate::wide::wide;

    let executable = wide(plan.executable.as_os_str());
    let working_dir = wide(plan.working_dir.as_os_str());
    let mut command_line = wide(plan.command_line());
    let inherited = std::env::vars_os().map(|(name, value)| {
        let utf16 = |text: std::ffi::OsString| text.encode_wide().collect();
        (utf16(name), utf16(value))
    });
    let mut environment = environment_block(inherited, &plan.environment());

    // SAFETY: strings and environment block are NUL-terminated and outlive the calls;
    // CreateProcessW may write to the command line, so its buffer is mutable.
    unsafe {
        let mut startup: STARTUPINFOW = zeroed();
        startup.cb = size_of::<STARTUPINFOW>() as u32;
        let mut process: PROCESS_INFORMATION = zeroed();
        let started = CreateProcessW(
            executable.as_ptr(),
            command_line.as_mut_ptr(),
            null(),
            null(),
            0,
            CREATE_UNICODE_ENVIRONMENT,
            environment.as_ptr().cast(),
            working_dir.as_ptr(),
            &startup,
            &mut process,
        ) != 0;
        let error = io::Error::last_os_error();
        erase(&mut environment);
        if started {
            CloseHandle(process.hThread);
            CloseHandle(process.hProcess);
            return Ok(());
        }

        if error.raw_os_error() != Some(ERROR_ELEVATION_REQUIRED as i32) {
            return Err(LaunchError::Start(error));
        }
        // Elevation through UAC (ShellExecuteExW) starts the game with a fresh environment, so
        // the key would be lost. An elevated launcher never gets here.
        if plan.pvf_key.is_some() || plan.persist_for_elevation().is_err() {
            return Err(LaunchError::NeedsAdministrator);
        }
        let parameters = wide(&plan.token);
        let mut info: SHELLEXECUTEINFOW = zeroed();
        info.cbSize = size_of::<SHELLEXECUTEINFOW>() as u32;
        info.fMask = SEE_MASK_NOASYNC | SEE_MASK_FLAG_NO_UI;
        info.lpFile = executable.as_ptr();
        info.lpParameters = parameters.as_ptr();
        info.lpDirectory = working_dir.as_ptr();
        info.nShow = SW_SHOWNORMAL;
        if ShellExecuteExW(&mut info) != 0 {
            Ok(())
        } else {
            Err(LaunchError::Start(io::Error::last_os_error()))
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fsutil::testdir::TestDir;
    use crate::gateway::mock::{MockTransport, Reply};
    use crate::gateway::sha256_hex;

    const KEY_A: &str = "-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n";
    const KEY_B: &str = "-----BEGIN PUBLIC KEY-----\nBBBB\n-----END PUBLIC KEY-----\n";

    fn config() -> LauncherConfig {
        LauncherConfig::parse(r#"{"gateway_url":"http://gate.example.com"}"#).unwrap()
    }

    fn key(pem: &str) -> Reply {
        Reply::Status(200, pem.into())
    }

    fn settings(protection: &str, pvf: Option<&[u8]>) -> Reply {
        let (sha256, size) = pvf.map_or(("".into(), 0), |p| (sha256_hex(p), p.len()));
        let body = format!(
            r#"{{"pvf_protection":"{protection}","pvf_expected_sha256":"{sha256}",
                "pvf_expected_size":{size}}}"#
        );
        Reply::Status(200, body.into())
    }

    fn login(with_key: bool) -> Login {
        let crypto = if with_key {
            format!(
                r#"{{"alg":"chacha20-rfc8439","key_hex":"{}","nonce_hex":"{}"}}"#,
                "ab".repeat(32),
                "cd".repeat(12)
            )
        } else {
            "null".into()
        };
        let body = format!("{{\"rsa_token\":\"QUJD\\n\",\"pvf_crypto\":{crypto}}}");
        let (client, _) = MockTransport::client(vec![Reply::Status(200, body.into())]);
        client.login("u", "p").unwrap()
    }

    const PLAIN: &[u8] = b"\x24\0\0\0guid and the rest";
    const CIPHER: &[u8] = b"\x9f\x01\x77\x20not readable";
    const INTEL: &[u8] = b"MZ Intel JPEG Library";
    const PROXY: &[u8] = b"MZ ARADGATE_IJL15_PROXY";

    fn game(pvf: Option<&[u8]>, with_module: bool) -> TestDir {
        let dir = TestDir::new();
        let data = dir.path().join("aradgate");
        fs::create_dir(&data).unwrap();
        fs::write(data.join("launcher.json"), "{}").unwrap();
        fs::write(dir.path().join("DNF.exe"), b"").unwrap();
        fs::write(dir.path().join("ijl15.dll"), INTEL).unwrap();
        if with_module {
            fs::write(data.join(assist_install::STAGED_DLL), PROXY).unwrap();
        }
        if let Some(pvf) = pvf {
            fs::write(dir.path().join(PVF_FILE), pvf).unwrap();
        }
        dir
    }

    fn prepare_game(
        dir: &TestDir,
        assist_enabled: bool,
        settings: Reply,
        with_key: bool,
    ) -> Result<LaunchPlan, LaunchError> {
        let config = LauncherConfig {
            assist_enabled,
            ..config()
        };
        let (client, _) = MockTransport::client(vec![settings, key(KEY_A)]);
        prepare(&client, &config, dir.path(), login(with_key))
    }

    fn proxy(dir: &TestDir) -> Vec<u8> {
        fs::read(dir.path().join("ijl15.dll")).unwrap()
    }

    fn read_key(dir: &TestDir) -> String {
        fs::read_to_string(dir.path().join(PUBLIC_KEY_FILE)).unwrap()
    }

    #[test]
    fn token_line_breaks_are_removed() {
        assert_eq!(normalize_token("QUJD\r\nREVG\n").unwrap(), "QUJDREVG");
        assert_eq!(normalize_token("QUI=").unwrap(), "QUI=");
        let full = format!("{}=", "aB+/".repeat(86).split_at(343).0);
        let wrapped: String = full
            .as_bytes()
            .chunks(76)
            .map(|l| format!("{}\n", String::from_utf8_lossy(l)))
            .collect();
        assert_eq!(normalize_token(&wrapped).unwrap(), full);
    }

    #[test]
    fn non_base64_tokens_are_rejected() {
        for bad in [
            "",
            "\n",
            "====",
            "QUJ",
            "QU=D",
            "Q===",
            "QUJD\" -x",
            "QUJ-",
            "中文中文",
        ] {
            assert_eq!(normalize_token(bad), None, "{bad:?}");
        }
    }

    #[test]
    fn command_line_quotes_the_path() {
        let plan = LaunchPlan {
            executable: PathBuf::from("C:\\My Games\\DNF.exe"),
            token: "QUJD".into(),
            working_dir: PathBuf::from("C:\\My Games"),
            pvf_key: None,
            assist_enabled: true,
            game_host: String::new(),
        };
        assert_eq!(plan.command_line(), "\"C:\\My Games\\DNF.exe\" QUJD");
    }

    #[test]
    fn missing_public_key_is_downloaded() {
        let dir = TestDir::new();
        let (client, mock) = MockTransport::client(vec![key(KEY_A)]);
        ensure_public_key(&client, dir.path()).unwrap();
        assert_eq!(read_key(&dir), KEY_A);
        assert_eq!(
            mock.requests.lock().unwrap()[0].url.path,
            "/api/v1/gateway/publickey"
        );
    }

    #[test]
    fn missing_public_key_and_offline_gateway_is_an_error() {
        let dir = TestDir::new();
        for reply in [Reply::Offline, key("<html>")] {
            let (client, _) = MockTransport::client(vec![reply]);
            let result = ensure_public_key(&client, dir.path());
            assert!(matches!(result, Err(LaunchError::PublicKey(_))));
            assert!(!dir.path().join(PUBLIC_KEY_FILE).exists());
        }
    }

    #[test]
    fn existing_public_key_is_kept_or_refreshed() {
        let dir = TestDir::new();
        let crlf = KEY_A.replace('\n', "\r\n");
        fs::write(dir.path().join(PUBLIC_KEY_FILE), &crlf).unwrap();

        let (client, _) = MockTransport::client(vec![key(KEY_A), Reply::Offline, key(KEY_B)]);
        ensure_public_key(&client, dir.path()).unwrap();
        assert_eq!(
            read_key(&dir),
            crlf,
            "same key with other line endings is untouched"
        );
        ensure_public_key(&client, dir.path()).unwrap();
        assert_eq!(
            read_key(&dir),
            crlf,
            "offline gateway keeps the packaged key"
        );
        ensure_public_key(&client, dir.path()).unwrap();
        assert_eq!(read_key(&dir), KEY_B, "rotated key replaces the old one");
    }

    #[test]
    fn prepare_builds_plan() {
        let dir = TestDir::new();
        fs::write(dir.path().join("DNF.exe"), b"").unwrap();
        let old = Reply::Status(200, r#"{"server_name":"S"}"#.into());
        let (client, _) = MockTransport::client(vec![old, key(KEY_A)]);
        let plan = prepare(&client, &config(), dir.path(), login(false)).unwrap();
        assert_eq!(plan.executable, dir.path().join("DNF.exe"));
        assert_eq!(plan.working_dir, dir.path());
        assert_eq!(plan.token, "QUJD");
        assert_eq!(plan.pvf_key, None);
        assert_eq!(read_key(&dir), KEY_A);
    }

    #[test]
    fn prepare_needs_the_gateway_settings() {
        let dir = game(Some(PLAIN), true);
        let result = prepare_game(&dir, true, Reply::Offline, false);
        assert!(matches!(result, Err(LaunchError::Settings(_))));
        assert_eq!(proxy(&dir), INTEL, "nothing was changed");
    }

    #[test]
    fn protection_mode_comes_from_the_gateway_first() {
        let effective = |gateway: &str, local: &str| {
            let gateway = GatewayConfig {
                pvf_protection: gateway.into(),
                ..Default::default()
            };
            let config = LauncherConfig {
                pvf_protection: local.into(),
                ..config()
            };
            PvfProtection::effective(&gateway, &config)
        };
        assert_eq!(effective("", "none"), PvfProtection::None);
        assert_eq!(effective("", ""), PvfProtection::None);
        assert_eq!(effective("", "verify"), PvfProtection::Verify);
        assert_eq!(effective("", "encrypt"), PvfProtection::Encrypt);
        assert_eq!(effective("none", "encrypt"), PvfProtection::None);
        assert_eq!(effective("verify", "none"), PvfProtection::Verify);
        assert_eq!(effective(" Encrypt ", "none"), PvfProtection::Encrypt);
        assert_eq!(effective("something", "verify"), PvfProtection::None);
    }

    #[test]
    fn verify_mode_accepts_only_the_expected_file() {
        let run = |pvf: Option<&[u8]>, expected| {
            prepare_game(&game(pvf, true), true, settings("verify", expected), false)
        };
        assert!(run(Some(PLAIN), Some(PLAIN)).is_ok());
        assert!(run(Some(PLAIN), None).is_ok(), "nothing to compare with");
        for (pvf, other) in [
            (PLAIN, &b"\x24\0\0\0guid and the resT"[..]),
            (PLAIN, &PLAIN[..8]),
        ] {
            let error = run(Some(pvf), Some(other)).unwrap_err();
            assert_eq!(
                error.to_string(),
                "本地 Script.pvf 校验不一致，请点击“检查更新”或联系服主获取最新客户端文件"
            );
        }
        for expected in [None, Some(PLAIN)] {
            assert!(matches!(run(None, expected), Err(LaunchError::PvfMissing)));
        }
        let result = prepare_game(
            &game(None, true),
            true,
            settings("none", Some(PLAIN)),
            false,
        );
        assert!(result.is_ok());
    }

    #[test]
    fn sha256_is_compared_in_any_case_and_across_buffers() {
        let dir = TestDir::new();
        let path = dir.path().join(PVF_FILE);
        let content: Vec<u8> = (0..2_500_000u32).map(|i| (i % 251) as u8).collect();
        fs::write(&path, &content).unwrap();
        let mut expected = GatewayConfig {
            pvf_expected_sha256: sha256_hex(&content).to_uppercase(),
            ..Default::default()
        };
        assert!(verify_pvf(&path, &expected).is_ok());
        expected.pvf_expected_sha256 = "garbage".into();
        assert!(verify_pvf(&path, &expected).is_err());
    }

    #[test]
    fn encrypt_mode_hands_over_the_key_and_installs_the_module() {
        for assist_enabled in [true, false] {
            let dir = game(Some(CIPHER), true);
            let reply = settings("encrypt", Some(CIPHER));
            let plan = prepare_game(&dir, assist_enabled, reply, true).unwrap();
            let key = format!("{}:{}", "ab".repeat(32), "cd".repeat(12));
            assert_eq!(
                plan.environment(),
                [
                    ("ARADGATE_PVF_KEY", Some(key.as_str())),
                    ("ARADGATE_ASSIST", (!assist_enabled).then_some("off")),
                    ("ARADGATE_GAME_HOST", None),
                ]
            );
            assert_eq!(proxy(&dir), PROXY);
            assert!(!format!("{plan:?}").contains("abab"));
            assert!(!plan.command_line().contains("abab"));
            for sub in ["", "aradgate"] {
                for entry in fs::read_dir(dir.path().join(sub)).unwrap() {
                    let path = entry.unwrap().path();
                    if path.is_file() {
                        let data = fs::read(&path).unwrap();
                        assert!(!data.windows(8).any(|w| w == b"abababab"), "{path:?}");
                    }
                }
            }
        }
    }

    #[test]
    fn encrypt_mode_reports_what_is_missing() {
        let run = |dir: &TestDir, expected, with_key| {
            prepare_game(dir, true, settings("encrypt", expected), with_key)
        };
        let result = run(&game(Some(CIPHER), true), Some(CIPHER), false);
        assert!(matches!(result, Err(LaunchError::PvfKeyMissing)));
        let result = run(&game(Some(CIPHER), false), Some(CIPHER), true);
        assert!(matches!(result, Err(LaunchError::PvfModuleMissing)));
        let result = run(&game(Some(PLAIN), true), Some(CIPHER), true);
        assert!(matches!(result, Err(LaunchError::PvfMismatch)));
        let result = run(&game(None, true), None, true);
        assert!(matches!(result, Err(LaunchError::PvfMissing)));
    }

    #[test]
    fn plain_pvf_never_needs_a_key() {
        let dir = game(Some(PLAIN), true);
        let plan = prepare_game(&dir, true, settings("encrypt", None), true).unwrap();
        assert_eq!(plan.pvf_key, None);
        assert_eq!(
            proxy(&dir),
            PROXY,
            "the mode asks for the module regardless"
        );
    }

    #[test]
    fn module_follows_the_settings() {
        let dir = game(Some(PLAIN), true);
        let run = |assist, mode, expected: &[u8]| {
            prepare_game(&dir, assist, settings(mode, None), false).unwrap();
            assert_eq!(proxy(&dir), expected, "{assist} {mode}");
        };
        run(false, "none", INTEL);
        run(true, "none", PROXY);
        run(false, "verify", INTEL);
        run(false, "encrypt", PROXY);
        run(false, "none", INTEL);
    }

    #[test]
    fn blocked_update_of_the_module_does_not_block_the_game() {
        let dir = game(Some(PLAIN), true);
        let blocker = dir.path().join("ijl15.dll.tmp");
        fs::create_dir(&blocker).unwrap();
        let result = prepare_game(&dir, true, settings("none", None), false);
        assert!(matches!(result, Err(LaunchError::Assist(_))), "{result:?}");
        assert_eq!(proxy(&dir), INTEL);

        let older = b"MZ older ARADGATE_IJL15_PROXY";
        fs::write(dir.path().join("ijl15.dll"), older).unwrap();
        assert!(prepare_game(&dir, true, settings("none", None), false).is_ok());
        assert_eq!(proxy(&dir), older);
    }

    fn host_settings(host: &str) -> Reply {
        Reply::Status(200, format!(r#"{{"game_host":"{host}"}}"#).into())
    }

    fn assist_ini(dir: &TestDir) -> AssistConfig {
        AssistConfig::load(&dir.path().join("aradgate")).unwrap()
    }

    #[test]
    fn game_host_comes_from_the_gateway_first() {
        let effective = |gateway: &str, local: &str| {
            let gateway = GatewayConfig {
                game_host: gateway.into(),
                ..Default::default()
            };
            let config = LauncherConfig {
                game_host: local.into(),
                ..config()
            };
            effective_game_host(&gateway, &config)
        };
        assert_eq!(effective("", ""), "");
        assert_eq!(effective("", "local.example.com"), "local.example.com");
        assert_eq!(effective(" . ", "203.0.113.7"), "203.0.113.7");
        assert_eq!(effective("gw.example.com", ""), "gw.example.com");
        assert_eq!(
            effective(" gw.example.com. ", "local.example.com"),
            "gw.example.com"
        );
        assert_eq!(effective("gw.example.com:7001", "local.example.com"), "");
        assert_eq!(effective("Start.DNF.tw.", ""), "");
    }

    #[test]
    fn game_host_validation_matches_the_assist_module() {
        let label = "a".repeat(63);
        let longest = format!("{label}.{label}.{label}.{}", "a".repeat(61));
        for host in ["a", "203.0.113.7", "1.example.com", "a-b.C2", &longest] {
            assert!(is_valid_game_host(host), "{host}");
        }
        let long_label = "a".repeat(64);
        let too_long = format!("{longest}a");
        for host in [
            "",
            ".",
            "a..b",
            ".a",
            "a.",
            "-a",
            "a-.b",
            "a b",
            "a:1",
            "http://a",
            "a_b",
            "游戏.example.com",
            "a\r\n[general]",
            "256.0.0.1",
            "1.2.3",
            "01.2.3.4",
            "7",
            "start.dnf.tw",
            "START.dnf.TW",
            &long_label,
            &too_long,
        ] {
            assert!(!is_valid_game_host(host), "{host:?}");
        }
    }

    #[test]
    fn game_host_needs_the_module_even_without_assist() {
        let dir = game(None, true);
        let plan = prepare_game(&dir, false, host_settings("game.example.com"), false).unwrap();
        assert_eq!(proxy(&dir), PROXY);
        assert_eq!(
            plan.environment(),
            [
                ("ARADGATE_PVF_KEY", None),
                ("ARADGATE_ASSIST", Some("off")),
                ("ARADGATE_GAME_HOST", Some("game.example.com")),
            ]
        );
        let ini = assist_ini(&dir);
        assert_eq!(ini.game_host, "game.example.com");
        assert!(ini.is_on(Switch::Enabled), "the player's choice is kept");

        let plan = prepare_game(&dir, false, host_settings(""), false).unwrap();
        assert_eq!(plan.game_host, "");
        assert_eq!(proxy(&dir), INTEL);
        assert_eq!(assist_ini(&dir), AssistConfig::default());
    }

    #[test]
    fn game_host_sync_keeps_other_assist_settings() {
        let dir = game(None, true);
        let data = dir.path().join("aradgate");
        let mut ini = AssistConfig::parse("[rules]\nsell_max_rarity=2\n");
        ini.set(Switch::Sell, false);
        ini.save(&data).unwrap();
        prepare_game(&dir, true, host_settings("203.0.113.7"), false).unwrap();
        let mut expected = ini.clone();
        expected.game_host = "203.0.113.7".into();
        assert_eq!(assist_ini(&dir), expected);
        prepare_game(&dir, true, host_settings(""), false).unwrap();
        assert_eq!(assist_ini(&dir), ini);
    }

    #[test]
    fn assist_ini_is_not_created_without_a_game_host() {
        let dir = game(None, true);
        prepare_game(&dir, true, host_settings(""), false).unwrap();
        assert!(!dir.path().join("aradgate").join(ASSIST_FILE).exists());
    }

    #[test]
    fn unwritable_assist_ini_only_matters_for_a_stale_game_host() {
        let dir = game(None, true);
        let blocker = dir.path().join("aradgate/aradgate_assist.ini.tmp");
        fs::create_dir(&blocker).unwrap();
        let plan = prepare_game(&dir, true, host_settings("game.example.com"), false).unwrap();
        assert_eq!(plan.game_host, "game.example.com");
        assert!(plan.persist_for_elevation().is_err());
        assert!(prepare_game(&dir, true, host_settings(""), false).is_ok());

        fs::remove_dir(&blocker).unwrap();
        prepare_game(&dir, true, host_settings("game.example.com"), false).unwrap();
        fs::create_dir(&blocker).unwrap();
        let result = prepare_game(&dir, true, host_settings(""), false);
        assert!(matches!(result, Err(LaunchError::AssistSettings(_))));
    }

    #[test]
    fn elevated_game_finds_everything_in_the_ini() {
        for assist_enabled in [true, false] {
            let dir = game(None, true);
            let reply = host_settings("game.example.com");
            let plan = prepare_game(&dir, assist_enabled, reply, false).unwrap();
            plan.persist_for_elevation().unwrap();
            let ini = assist_ini(&dir);
            assert_eq!(ini.game_host, "game.example.com");
            assert_eq!(ini.is_on(Switch::Enabled), assist_enabled);
        }
    }

    #[test]
    fn environment_block_layout() {
        let utf16 = |s: &str| s.encode_utf16().collect::<Vec<_>>();
        let block = |vars: &[(&str, &str)], changes: &[(&str, Option<&str>)]| {
            let vars = vars.iter().map(|(n, v)| (utf16(n), utf16(v)));
            String::from_utf16(&environment_block(vars, changes)).unwrap()
        };
        let vars = [
            ("=C:", "C:\\x"),
            ("Path", "a;b=c"),
            ("aradgate_pvf_key", "stale"),
            ("TEMP", "中文"),
        ];
        assert_eq!(
            block(
                &vars,
                &[("ARADGATE_PVF_KEY", Some("k:n")), ("ARADGATE_ASSIST", None)]
            ),
            "=C:=C:\\x\0ARADGATE_PVF_KEY=k:n\0Path=a;b=c\0TEMP=中文\0\0"
        );
        assert_eq!(
            block(&vars[1..3], &[("ARADGATE_PVF_KEY", None)]),
            "Path=a;b=c\0\0"
        );
        assert_eq!(block(&[], &[]), "\0\0");
        assert_eq!(
            block(
                &[("aradgate_game_host", "stale"), ("TEMP", "x")],
                &[
                    ("ARADGATE_PVF_KEY", Some("k:n")),
                    ("ARADGATE_ASSIST", Some("off")),
                    ("ARADGATE_GAME_HOST", Some("game.example.com")),
                ]
            ),
            "ARADGATE_ASSIST=off\0ARADGATE_GAME_HOST=game.example.com\0\
             ARADGATE_PVF_KEY=k:n\0TEMP=x\0\0"
        );
    }

    #[test]
    fn prepare_rejects_missing_or_outside_executable() {
        let dir = TestDir::new();
        let (client, _) = MockTransport::client(vec![]);
        for name in ["DNF.exe", "../DNF.exe", "C:\\Windows\\notepad.exe"] {
            let config = LauncherConfig {
                dnf_executable: name.into(),
                ..config()
            };
            let result = prepare(&client, &config, dir.path(), login(false));
            assert!(
                matches!(result, Err(LaunchError::GameNotFound(_))),
                "{name}"
            );
        }
    }
}
