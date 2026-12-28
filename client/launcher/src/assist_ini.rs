use std::fmt::Write as _;
use std::fs;
use std::io;
use std::path::Path;

use crate::fsutil::{strip_bom, write_atomic};

pub const ASSIST_FILE: &str = "aradgate_assist.ini";
const MAX_GAME_HOST: usize = 255;

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Switch {
    Enabled,
    AllowHotkeys,
    SkipRoom,
    AutoPickup,
    OpenWarehouse,
    RepairAll,
    RepairEquipped,
    Disassemble,
    Sell,
    EpicNoConfirm,
    SssRating,
}

impl Switch {
    pub const ALL: [Self; 11] = [
        Self::Enabled,
        Self::AllowHotkeys,
        Self::SkipRoom,
        Self::AutoPickup,
        Self::OpenWarehouse,
        Self::RepairAll,
        Self::RepairEquipped,
        Self::Disassemble,
        Self::Sell,
        Self::EpicNoConfirm,
        Self::SssRating,
    ];

    pub fn section(self) -> &'static str {
        match self {
            Self::Enabled | Self::AllowHotkeys => "general",
            _ => "features",
        }
    }

    pub fn key(self) -> &'static str {
        match self {
            Self::Enabled => "enabled",
            Self::AllowHotkeys => "allow_hotkeys",
            Self::SkipRoom => "skip_room",
            Self::AutoPickup => "auto_pickup",
            Self::OpenWarehouse => "open_warehouse",
            Self::RepairAll => "repair_all",
            Self::RepairEquipped => "repair_equipped",
            Self::Disassemble => "disassemble",
            Self::Sell => "sell",
            Self::EpicNoConfirm => "epic_no_confirm",
            Self::SssRating => "sss_rating",
        }
    }

    pub fn label(self) -> &'static str {
        match self {
            Self::Enabled => "内辅总开关",
            Self::AllowHotkeys => "允许热键",
            Self::SkipRoom => "顺图（Alt+方向键）",
            Self::AutoPickup => "自动拾取",
            Self::OpenWarehouse => "呼出仓库",
            Self::RepairAll => "修理",
            Self::RepairEquipped => "修理穿戴",
            Self::Disassemble => "分解",
            Self::Sell => "出售",
            Self::EpicNoConfirm => "史诗免确认",
            Self::SssRating => "评分开关",
        }
    }
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Hotkey {
    OpenWarehouse,
    RepairAll,
    RepairEquipped,
    Disassemble,
    Sell,
    AutoPickupToggle,
}

impl Hotkey {
    pub const ALL: [Self; 6] = [
        Self::OpenWarehouse,
        Self::RepairAll,
        Self::RepairEquipped,
        Self::Disassemble,
        Self::Sell,
        Self::AutoPickupToggle,
    ];

    pub fn key(self) -> &'static str {
        match self {
            Self::OpenWarehouse => "open_warehouse",
            Self::RepairAll => "repair_all",
            Self::RepairEquipped => "repair_equipped",
            Self::Disassemble => "disassemble",
            Self::Sell => "sell",
            Self::AutoPickupToggle => "auto_pickup_toggle",
        }
    }

    pub fn label(self) -> &'static str {
        match self {
            Self::OpenWarehouse => "呼出仓库",
            Self::RepairAll => "修理",
            Self::RepairEquipped => "修理穿戴",
            Self::Disassemble => "分解",
            Self::Sell => "出售",
            Self::AutoPickupToggle => "自动拾取切换",
        }
    }
}

#[derive(Debug, Clone, PartialEq, Eq)]
pub struct AssistConfig {
    switches: [bool; Switch::ALL.len()],
    hotkeys: [u8; Hotkey::ALL.len()],
    pub config_reload_ms: u32,
    pub game_host: String,
    unknown: Vec<(String, String, String)>,
}

impl Default for AssistConfig {
    fn default() -> Self {
        Self {
            switches: [true; Switch::ALL.len()],
            hotkeys: [113, 114, 115, 116, 117, 118],
            config_reload_ms: 1000,
            game_host: String::new(),
            unknown: Vec::new(),
        }
    }
}

impl AssistConfig {
    pub fn is_on(&self, switch: Switch) -> bool {
        self.switches[switch as usize]
    }

    pub fn set(&mut self, switch: Switch, on: bool) {
        self.switches[switch as usize] = on;
    }

    pub fn hotkey(&self, hotkey: Hotkey) -> u8 {
        self.hotkeys[hotkey as usize]
    }

    pub fn set_hotkey(&mut self, hotkey: Hotkey, vk: u8) {
        self.hotkeys[hotkey as usize] = vk;
    }

    pub fn hotkey_conflict(&self) -> Option<(Hotkey, Hotkey)> {
        Hotkey::ALL.iter().enumerate().find_map(|(i, &a)| {
            Hotkey::ALL[i + 1..]
                .iter()
                .find(|&&b| self.hotkey(a) != 0 && self.hotkey(a) == self.hotkey(b))
                .map(|&b| (a, b))
        })
    }

    pub fn parse(text: &str) -> Self {
        let mut config = Self::default();
        let mut section = String::new();

        for line in strip_bom(text).lines() {
            let line = line.trim();
            if line.is_empty() || line.starts_with([';', '#']) {
                continue;
            }
            if let Some(name) = line.strip_prefix('[').and_then(|l| l.split(']').next()) {
                section = name.trim().to_ascii_lowercase();
                continue;
            }
            let Some((key, value)) = line.split_once('=') else {
                continue;
            };
            let key = key.trim().to_ascii_lowercase();
            let value = value.split(" ;").next().unwrap_or("").trim();
            config.apply(&section, &key, value);
        }
        config
    }

    fn apply(&mut self, section: &str, key: &str, value: &str) {
        if let Some(&switch) = Switch::ALL
            .iter()
            .find(|s| s.section() == section && s.key() == key)
        {
            if let Some(on) = parse_bool(value) {
                self.set(switch, on);
            }
        } else if section == "general" && key == "config_reload_ms" {
            if let Ok(ms) = value.parse() {
                self.config_reload_ms = ms;
            }
        } else if section == "network" && key == "game_host" {
            if value.len() <= MAX_GAME_HOST {
                self.game_host = value.into();
            }
        } else if let Some(&hotkey) = Hotkey::ALL
            .iter()
            .find(|h| section == "hotkeys" && h.key() == key)
        {
            if let Ok(vk) = value.parse() {
                self.set_hotkey(hotkey, vk);
            }
        } else {
            self.unknown
                .push((section.into(), key.into(), value.into()));
        }
    }

    pub fn to_ini(&self) -> String {
        let mut out = String::new();
        self.write_section(&mut out, "general");
        let _ = writeln!(out, "config_reload_ms={}", self.config_reload_ms);
        self.write_unknown(&mut out, "general");

        out.push('\n');
        self.write_section(&mut out, "features");
        self.write_unknown(&mut out, "features");

        out.push_str("\n[hotkeys]\n");
        out.push_str("; Windows Virtual-Key codes (e.g. VK_F1=112 .. VK_F8=119), 0 = unset\n");
        for hotkey in Hotkey::ALL {
            let _ = writeln!(out, "{}={}", hotkey.key(), self.hotkey(hotkey));
        }
        self.write_unknown(&mut out, "hotkeys");
        out.push_str("; skip_room uses ALT + Arrow keys (Up/Down/Left/Right) inside dungeon\n");

        let mut written: Vec<&str> = vec!["", "general", "features", "hotkeys"];
        if !self.game_host.is_empty() {
            let _ = writeln!(out, "\n[network]\ngame_host={}", self.game_host);
            self.write_unknown(&mut out, "network");
            written.push("network");
        }
        for (section, _, _) in &self.unknown {
            if !written.contains(&section.as_str()) {
                written.push(section);
                let _ = writeln!(out, "\n[{section}]");
                self.write_unknown(&mut out, section);
            }
        }
        out.replace('\n', "\r\n")
    }

    fn write_section(&self, out: &mut String, section: &str) {
        let _ = writeln!(out, "[{section}]");
        for switch in Switch::ALL.into_iter().filter(|s| s.section() == section) {
            let _ = writeln!(out, "{}={}", switch.key(), u8::from(self.is_on(switch)));
        }
    }

    fn write_unknown(&self, out: &mut String, section: &str) {
        for (_, key, value) in self.unknown.iter().filter(|(s, _, _)| s == section) {
            let _ = writeln!(out, "{key}={value}");
        }
    }

    pub fn load(dir: &Path) -> io::Result<Self> {
        match fs::read(dir.join(ASSIST_FILE)) {
            Ok(bytes) => Ok(Self::parse(&String::from_utf8_lossy(&bytes))),
            Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(Self::default()),
            Err(e) => Err(e),
        }
    }

    pub fn save(&self, dir: &Path) -> io::Result<()> {
        write_atomic(&dir.join(ASSIST_FILE), self.to_ini().as_bytes())
    }
}

fn parse_bool(value: &str) -> Option<bool> {
    match value.to_ascii_lowercase().as_str() {
        "1" | "true" | "yes" | "on" => Some(true),
        "0" | "false" | "no" | "off" => Some(false),
        _ => None,
    }
}

pub fn selectable_keys() -> Vec<u8> {
    let function = 0x70..=0x7Bu8;
    let digits = b'0'..=b'9';
    let letters = b'A'..=b'Z';
    let numpad = 0x60..=0x69u8;
    let navigation = [0x2D, 0x2E, 0x24, 0x23, 0x21, 0x22, 0xC0];
    std::iter::once(0)
        .chain(function)
        .chain(navigation)
        .chain(digits)
        .chain(letters)
        .chain(numpad)
        .collect()
}

pub fn key_name(vk: u8) -> String {
    match vk {
        0 => "无".into(),
        0x70..=0x87 => format!("F{}", vk - 0x6F),
        b'0'..=b'9' | b'A'..=b'Z' => char::from(vk).to_string(),
        0x60..=0x69 => format!("小键盘 {}", vk - 0x60),
        0x2D => "Insert".into(),
        0x2E => "Delete".into(),
        0x24 => "Home".into(),
        0x23 => "End".into(),
        0x21 => "Page Up".into(),
        0x22 => "Page Down".into(),
        0xC0 => "~".into(),
        _ => format!("键码 {vk}"),
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fsutil::testdir::TestDir;

    const DOCUMENTED: &str = "[general]\nenabled=1\nallow_hotkeys=1\nconfig_reload_ms=1000\n\n\
        [features]\nskip_room=1\nauto_pickup=1\nopen_warehouse=1\nrepair_all=1\n\
        repair_equipped=1\ndisassemble=1\nsell=1\nepic_no_confirm=1\nsss_rating=1\n\n\
        [hotkeys]\n; Windows Virtual-Key codes (e.g. VK_F1=112 .. VK_F8=119)\n\
        open_warehouse=113\nrepair_all=114\nrepair_equipped=115\ndisassemble=116\nsell=117\n\
        auto_pickup_toggle=118\n";

    #[test]
    fn documented_file_equals_defaults() {
        assert_eq!(AssistConfig::parse(DOCUMENTED), AssistConfig::default());
    }

    #[test]
    fn output_contains_every_documented_entry() {
        let ini = AssistConfig::default().to_ini();
        for line in DOCUMENTED
            .lines()
            .filter(|l| l.contains('=') && !l.starts_with(';'))
        {
            assert!(ini.lines().any(|l| l == line), "missing {line}");
        }
        assert_eq!(ini.matches('\n').count(), ini.matches("\r\n").count());
    }

    #[test]
    fn every_switch_and_hotkey_round_trips_independently() {
        for switch in Switch::ALL {
            let mut config = AssistConfig::default();
            config.set(switch, false);
            let parsed = AssistConfig::parse(&config.to_ini());
            assert_eq!(parsed, config);
            assert_eq!(Switch::ALL.iter().filter(|s| !parsed.is_on(**s)).count(), 1);
        }
        for hotkey in Hotkey::ALL {
            let mut config = AssistConfig::default();
            config.set_hotkey(hotkey, 0x41);
            assert_eq!(AssistConfig::parse(&config.to_ini()), config);
        }
    }

    #[test]
    fn same_key_name_in_two_sections_is_not_confused() {
        let c = AssistConfig::parse("[features]\nsell=0\n[hotkeys]\nsell=65\n");
        assert!(!c.is_on(Switch::Sell));
        assert_eq!(c.hotkey(Hotkey::Sell), 65);
        assert!(c.is_on(Switch::RepairAll));
    }

    #[test]
    fn parser_is_lenient() {
        let c = AssistConfig::parse(
            "\u{feff}; top\r\n[General]\r\n Enabled = OFF \r\nallow_hotkeys=maybe\r\n\
             config_reload_ms=250 ; fast\r\ngarbage\r\n[HOTKEYS]\r\nsell=999\r\nrepair_all=65\r\n",
        );
        assert!(!c.is_on(Switch::Enabled));
        assert!(
            c.is_on(Switch::AllowHotkeys),
            "malformed value keeps the default"
        );
        assert_eq!(c.config_reload_ms, 250);
        assert_eq!(
            c.hotkey(Hotkey::Sell),
            117,
            "out-of-range code keeps the default"
        );
        assert_eq!(c.hotkey(Hotkey::RepairAll), 65);
    }

    #[test]
    fn unknown_entries_survive_saving() {
        let source = "[general]\nx=1\n[features]\nwidescreen=1\n[display]\nwidth=1920\n";
        let ini = AssistConfig::parse(source).to_ini();
        let again = AssistConfig::parse(&ini);
        assert_eq!(again.to_ini(), ini);
        let expect = |s: &str, k: &str, v: &str| {
            assert!(
                again.unknown.contains(&(s.into(), k.into(), v.into())),
                "{s}.{k}"
            );
        };
        expect("general", "x", "1");
        expect("features", "widescreen", "1");
        expect("display", "width", "1920");
    }

    #[test]
    fn game_host_round_trips_and_is_only_written_when_set() {
        let mut config = AssistConfig::default();
        assert!(!config.to_ini().contains("network"));
        config.game_host = "game.example.com".into();
        let ini = config.to_ini();
        let default = AssistConfig::default().to_ini();
        assert_eq!(
            ini,
            format!("{default}\r\n[network]\r\ngame_host=game.example.com\r\n")
        );
        assert_eq!(AssistConfig::parse(&ini), config);

        let source = "[rules]\nx=1\n[ Network ]\n Game_Host = 203.0.113.7 ; note\nmtu=1400\n";
        let mut config = AssistConfig::parse(source);
        assert_eq!(config.game_host, "203.0.113.7");
        let ini = config.to_ini();
        assert_eq!(ini.matches("[network]").count(), 1);
        assert_eq!(AssistConfig::parse(&ini).to_ini(), ini);
        config.game_host.clear();
        let ini = config.to_ini();
        assert!(ini.contains("[network]\r\nmtu=1400") && !ini.contains("game_host"));

        let too_long = format!("[network]\ngame_host={}\n", "a".repeat(256));
        assert_eq!(AssistConfig::parse(&too_long).game_host, "");
    }

    #[test]
    fn output_matches_the_files_shared_with_the_assist_module() {
        let default = include_str!("../../assist/tests/fixtures/default.ini");
        assert_eq!(AssistConfig::default().to_ini(), default);

        let customized = include_str!("../../assist/tests/fixtures/customized.ini");
        let config = AssistConfig::parse(customized);
        assert_eq!(config.to_ini(), customized, "nothing is lost when saving");
        for (i, switch) in Switch::ALL.into_iter().enumerate() {
            assert_eq!(config.is_on(switch), i % 2 == 0, "{}", switch.key());
        }
        assert_eq!(config.config_reload_ms, 2500);
        assert_eq!(
            Hotkey::ALL.map(|h| config.hotkey(h)),
            [0, 65, 192, 45, 96, 123]
        );
    }

    #[test]
    fn detects_hotkey_conflicts_but_allows_unset() {
        let mut c = AssistConfig::default();
        assert_eq!(c.hotkey_conflict(), None);
        c.set_hotkey(Hotkey::Sell, c.hotkey(Hotkey::RepairAll));
        assert_eq!(c.hotkey_conflict(), Some((Hotkey::RepairAll, Hotkey::Sell)));
        c.set_hotkey(Hotkey::Sell, 0);
        c.set_hotkey(Hotkey::RepairAll, 0);
        assert_eq!(c.hotkey_conflict(), None);
    }

    #[test]
    fn file_round_trip_and_missing_file() {
        let dir = TestDir::new();
        assert_eq!(
            AssistConfig::load(dir.path()).unwrap(),
            AssistConfig::default()
        );
        let mut c = AssistConfig::default();
        c.set(Switch::AutoPickup, false);
        c.save(dir.path()).unwrap();
        assert_eq!(AssistConfig::load(dir.path()).unwrap(), c);
    }

    #[test]
    fn selectable_keys_are_unique_and_named() {
        let keys = selectable_keys();
        let mut names: Vec<_> = keys.iter().map(|&k| key_name(k)).collect();
        names.sort();
        names.dedup();
        assert_eq!(names.len(), keys.len());
        assert_eq!(key_name(113), "F2");
        for hotkey in Hotkey::ALL {
            assert!(keys.contains(&AssistConfig::default().hotkey(hotkey)));
        }
    }
}
