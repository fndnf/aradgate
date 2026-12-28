#![cfg_attr(windows, windows_subsystem = "windows")]

use std::path::{Path, PathBuf};
use std::process::ExitCode;

use aradgate_launcher::assist_ini::AssistConfig;
use aradgate_launcher::config::{data_dir, ConfigError, LauncherConfig};
use aradgate_launcher::gateway::sha256_hex;
use aradgate_launcher::launch::normalize_token;

fn main() -> ExitCode {
    let argument = std::env::args().nth(1);
    match argument.as_deref() {
        Some("--version" | "-V") => {
            attach_parent_console();
            println!("{}", version());
            ExitCode::SUCCESS
        }
        Some("--self-test") => {
            attach_parent_console();
            self_test(&client_dir())
        }
        Some(other) => {
            attach_parent_console();
            eprintln!("unknown argument {other:?}; supported: --version, --self-test");
            ExitCode::from(2)
        }
        None => run(),
    }
}

#[cfg(windows)]
fn run() -> ExitCode {
    aradgate_launcher::gui_win32::run(client_dir())
}

#[cfg(not(windows))]
fn run() -> ExitCode {
    println!("The launcher GUI is only available on Windows; running diagnostics instead.");
    self_test(&client_dir())
}

fn version() -> String {
    format!(
        "aradgate-launcher {} ({}-{})",
        env!("CARGO_PKG_VERSION"),
        std::env::consts::OS,
        std::env::consts::ARCH
    )
}

fn client_dir() -> PathBuf {
    std::env::current_exe()
        .ok()
        .and_then(|exe| exe.parent().map(Path::to_path_buf))
        .unwrap_or_else(|| PathBuf::from("."))
}

fn self_test(dir: &Path) -> ExitCode {
    println!("{}", version());

    let sha256 = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
    let defaults = AssistConfig::default();
    let config = match LauncherConfig::load(&data_dir(dir)) {
        Ok(config) => Ok(format!("gateway {}", config.gateway_url)),
        Err(ConfigError::Missing) => Ok("not present, skipped".into()),
        Err(e) => Err(e.to_string()),
    };
    let checks = [
        ("sha256", expect(sha256_hex(b"abc") == sha256)),
        (
            "assist ini",
            expect(AssistConfig::parse(&defaults.to_ini()) == defaults),
        ),
        (
            "token",
            expect(normalize_token("QUJD\r\n").as_deref() == Some("QUJD")),
        ),
        ("http stack", http_stack()),
        ("launcher.json", config),
    ];

    let mut passed = true;
    for (name, result) in checks {
        match result {
            Ok(detail) => println!("[ ok ] {name}: {detail}"),
            Err(detail) => {
                passed = false;
                println!("[FAIL] {name}: {detail}");
            }
        }
    }
    if passed {
        ExitCode::SUCCESS
    } else {
        ExitCode::FAILURE
    }
}

fn expect(condition: bool) -> Result<String, String> {
    if condition {
        Ok("passed".into())
    } else {
        Err("unexpected result".into())
    }
}

#[cfg(windows)]
fn http_stack() -> Result<String, String> {
    aradgate_launcher::winhttp::WinHttpTransport::new()
        .map(|_| "WinHTTP session opened".into())
        .map_err(|e| e.to_string())
}

#[cfg(not(windows))]
fn http_stack() -> Result<String, String> {
    Ok("WinHTTP is Windows-only, skipped".into())
}

#[cfg(windows)]
fn attach_parent_console() {
    use windows_sys::Win32::System::Console::{
        AttachConsole, GetStdHandle, ATTACH_PARENT_PROCESS, STD_OUTPUT_HANDLE,
    };
    unsafe {
        if GetStdHandle(STD_OUTPUT_HANDLE).is_null() {
            AttachConsole(ATTACH_PARENT_PROCESS);
        }
    }
}

#[cfg(not(windows))]
fn attach_parent_console() {}
