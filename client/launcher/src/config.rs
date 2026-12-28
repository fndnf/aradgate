use std::fmt;
use std::fs;
use std::io;
use std::path::{Path, PathBuf};

use serde::{Deserialize, Serialize};

use crate::fsutil::{strip_bom, write_atomic};
use crate::gateway::BaseUrl;

pub const CONFIG_FILE: &str = "launcher.json";
pub const STATE_FILE: &str = "launcher_state.json";
pub const DATA_DIR: &str = "aradgate";

pub fn data_dir(client_dir: &Path) -> PathBuf {
    let dir = client_dir.join(DATA_DIR);
    if dir.join(CONFIG_FILE).is_file() {
        dir
    } else {
        client_dir.to_path_buf()
    }
}

#[derive(Debug, Clone, PartialEq, Eq, Serialize, Deserialize)]
pub struct LauncherConfig {
    #[serde(default = "default_version")]
    pub version: u32,
    #[serde(default = "default_server_name")]
    pub server_name: String,
    pub gateway_url: String,
    #[serde(default = "default_true")]
    pub announcement_enabled: bool,
    #[serde(default)]
    pub hot_update_enabled: bool,
    #[serde(default = "default_true")]
    pub assist_enabled: bool,
    #[serde(default = "default_executable")]
    pub dnf_executable: String,
    #[serde(default = "default_pvf_protection")]
    pub pvf_protection: String,
    #[serde(default)]
    pub game_host: String,
}

fn default_version() -> u32 {
    1
}
fn default_server_name() -> String {
    "AradGate".into()
}
fn default_true() -> bool {
    true
}
fn default_executable() -> String {
    "DNF.exe".into()
}
fn default_pvf_protection() -> String {
    "none".into()
}

#[derive(Debug)]
pub enum ConfigError {
    Missing,
    Io(io::Error),
    Json(serde_json::Error),
    GatewayUrl(String),
}

impl fmt::Display for ConfigError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        match self {
            Self::Missing => write!(
                f,
                "未找到 {CONFIG_FILE}。请将登录器压缩包完整解压到游戏客户端目录后再运行。"
            ),
            Self::Io(e) => write!(f, "无法读取 {CONFIG_FILE}：{e}"),
            Self::Json(e) => write!(f, "{CONFIG_FILE} 格式错误：{e}"),
            Self::GatewayUrl(url) => write!(
                f,
                "{CONFIG_FILE} 中的 gateway_url 无效：“{url}”，应以 http:// 或 https:// 开头。"
            ),
        }
    }
}

impl std::error::Error for ConfigError {}

impl LauncherConfig {
    pub fn load(dir: &Path) -> Result<Self, ConfigError> {
        let text = fs::read_to_string(dir.join(CONFIG_FILE)).map_err(|e| match e.kind() {
            io::ErrorKind::NotFound => ConfigError::Missing,
            _ => ConfigError::Io(e),
        })?;
        Self::parse(&text)
    }

    pub fn parse(text: &str) -> Result<Self, ConfigError> {
        let config: Self = serde_json::from_str(strip_bom(text)).map_err(ConfigError::Json)?;
        if BaseUrl::parse(&config.gateway_url).is_none() {
            return Err(ConfigError::GatewayUrl(config.gateway_url));
        }
        Ok(config)
    }
}

#[derive(Debug, Clone, Default, PartialEq, Eq, Serialize, Deserialize)]
#[serde(default)]
pub struct LauncherState {
    pub remember_username: bool,
    pub remember_password: bool,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub username: Option<String>,
    #[serde(skip_serializing_if = "Option::is_none")]
    pub password: Option<String>,
}

impl LauncherState {
    pub fn new(
        username: &str,
        password: &str,
        remember_username: bool,
        remember_password: bool,
    ) -> Self {
        let remember_username = remember_username || remember_password;
        Self {
            remember_username,
            remember_password,
            username: remember_username.then(|| username.to_owned()),
            password: remember_password.then(|| password.to_owned()),
        }
    }

    pub fn load(dir: &Path) -> Self {
        fs::read_to_string(dir.join(STATE_FILE))
            .ok()
            .and_then(|text| serde_json::from_str(strip_bom(&text)).ok())
            .unwrap_or_default()
    }

    pub fn save(&self, dir: &Path) -> io::Result<()> {
        let json = serde_json::to_vec_pretty(self)?;
        write_atomic(&dir.join(STATE_FILE), &json)
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fsutil::testdir::TestDir;

    const DOCUMENTED: &str = r#"{
        "version": 1,
        "server_name": "AradGate 70",
        "gateway_url": "http://gate.example.com:8080",
        "announcement_enabled": true,
        "hot_update_enabled": false,
        "assist_enabled": true,
        "dnf_executable": "DNF.exe"
    }"#;

    #[test]
    fn parses_documented_config() {
        let c = LauncherConfig::parse(DOCUMENTED).unwrap();
        assert_eq!(c.version, 1);
        assert_eq!(c.server_name, "AradGate 70");
        assert_eq!(c.gateway_url, "http://gate.example.com:8080");
        assert!(c.announcement_enabled && c.assist_enabled);
        assert!(!c.hot_update_enabled);
        assert_eq!(c.dnf_executable, "DNF.exe");
    }

    #[test]
    fn applies_defaults_and_accepts_bom_and_unknown_fields() {
        let c = LauncherConfig::parse(
            "\u{feff}{\"gateway_url\":\"https://gate.example.com\",\"future\":1}",
        )
        .unwrap();
        assert!(!c.hot_update_enabled, "hot update must default to off");
        assert!(c.announcement_enabled && c.assist_enabled);
        assert_eq!(c.dnf_executable, "DNF.exe");
        assert_eq!(c.pvf_protection, "none");
        assert_eq!(c.game_host, "");
    }

    #[test]
    fn reports_config_problems() {
        let dir = TestDir::new();
        assert!(matches!(
            LauncherConfig::load(dir.path()),
            Err(ConfigError::Missing)
        ));
        assert!(matches!(
            LauncherConfig::parse("{"),
            Err(ConfigError::Json(_))
        ));
        assert!(matches!(
            LauncherConfig::parse("{}"),
            Err(ConfigError::Json(_))
        ));
        assert!(matches!(
            LauncherConfig::parse(r#"{"gateway_url":"ftp://x"}"#),
            Err(ConfigError::GatewayUrl(_))
        ));
    }

    #[test]
    fn loads_config_from_directory() {
        let dir = TestDir::new();
        fs::write(dir.path().join(CONFIG_FILE), DOCUMENTED).unwrap();
        assert_eq!(
            LauncherConfig::load(dir.path()).unwrap().server_name,
            "AradGate 70"
        );
    }

    #[test]
    fn data_directory_is_preferred_over_the_flat_layout() {
        let dir = TestDir::new();
        let sub = dir.path().join(DATA_DIR);
        assert_eq!(data_dir(dir.path()), dir.path());
        fs::write(dir.path().join(CONFIG_FILE), DOCUMENTED).unwrap();
        assert_eq!(data_dir(dir.path()), dir.path());
        fs::create_dir(&sub).unwrap();
        assert_eq!(data_dir(dir.path()), dir.path());

        let clean = DOCUMENTED.replace("AradGate 70", "clean").replace(
            "\"version\": 1,",
            "\"version\": 1, \"pvf_protection\": \"verify\", \"game_host\": \"game.example.com\",",
        );
        fs::write(sub.join(CONFIG_FILE), clean).unwrap();
        assert_eq!(data_dir(dir.path()), sub);
        let config = LauncherConfig::load(&data_dir(dir.path())).unwrap();
        assert_eq!(config.server_name, "clean");
        assert_eq!(config.pvf_protection, "verify");
        assert_eq!(config.game_host, "game.example.com");
    }

    #[test]
    fn state_round_trips() {
        let dir = TestDir::new();
        let state = LauncherState::new("player", "p\"w", true, true);
        state.save(dir.path()).unwrap();
        assert_eq!(LauncherState::load(dir.path()), state);
    }

    #[test]
    fn state_only_keeps_what_was_requested() {
        let dir = TestDir::new();
        LauncherState::new("player", "secret", true, false)
            .save(dir.path())
            .unwrap();
        let raw = fs::read_to_string(dir.path().join(STATE_FILE)).unwrap();
        assert!(raw.contains("player") && !raw.contains("secret"));

        LauncherState::new("player", "secret", false, false)
            .save(dir.path())
            .unwrap();
        let raw = fs::read_to_string(dir.path().join(STATE_FILE)).unwrap();
        assert!(!raw.contains("player") && !raw.contains("secret"));

        assert!(LauncherState::new("player", "secret", false, true).remember_username);
    }

    #[test]
    fn missing_or_corrupt_state_is_empty() {
        let dir = TestDir::new();
        assert_eq!(LauncherState::load(dir.path()), LauncherState::default());
        fs::write(dir.path().join(STATE_FILE), "not json").unwrap();
        assert_eq!(LauncherState::load(dir.path()), LauncherState::default());
    }
}
