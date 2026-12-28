use std::fs;
use std::io;
use std::path::Path;

use crate::fsutil::write_atomic;

pub const STAGED_DLL: &str = "assist_x86.dll";
pub const PROXY_DLL: &str = "ijl15.dll";
pub const ORIGINAL_DLL: &str = "ijl15_orig.dll";

pub const ARADGATE_PROXY_MARKER: &[u8] = b"ARADGATE_IJL15_PROXY";
const LEGACY_PROXY_TEXT: &[u8] = b"ijl15_orig.dll is missing";

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum ProxyChange {
    None,
    Installed,
    Restored,
}

fn contains(data: &[u8], text: &[u8]) -> bool {
    data.windows(text.len()).any(|w| w == text)
}

fn read_optional(path: &Path) -> io::Result<Option<Vec<u8>>> {
    match fs::read(path) {
        Ok(data) => Ok(Some(data)),
        Err(e) if e.kind() == io::ErrorKind::NotFound => Ok(None),
        Err(e) => Err(e),
    }
}

pub fn is_installed(client_dir: &Path) -> bool {
    fs::read(client_dir.join(PROXY_DLL)).is_ok_and(|dll| contains(&dll, ARADGATE_PROXY_MARKER))
}

pub fn sync(client_dir: &Path, data_dir: &Path, needed: bool) -> io::Result<ProxyChange> {
    if needed {
        install(client_dir, data_dir)
    } else {
        restore(client_dir)
    }
}

fn install(client_dir: &Path, data_dir: &Path) -> io::Result<ProxyChange> {
    let (proxy, original) = (client_dir.join(PROXY_DLL), client_dir.join(ORIGINAL_DLL));
    let Some(staged) = read_optional(&data_dir.join(STAGED_DLL))? else {
        return Ok(ProxyChange::None);
    };
    if !contains(&staged, ARADGATE_PROXY_MARKER) {
        return Err(io::Error::new(
            io::ErrorKind::InvalidData,
            format!("{STAGED_DLL} 已损坏，请重新解压登录器压缩包"),
        ));
    }

    let current = read_optional(&proxy)?;
    if current.as_ref() == Some(&staged) {
        return Ok(ProxyChange::None);
    }
    let is_clients_own = current.is_some_and(|dll| {
        !contains(&dll, ARADGATE_PROXY_MARKER) && !contains(&dll, LEGACY_PROXY_TEXT)
    });
    let keep = is_clients_own && !original.try_exists()?;
    if keep {
        fs::rename(&proxy, &original)?;
    }
    if let Err(e) = write_atomic(&proxy, &staged) {
        if keep {
            // DNF.exe does not start without an ijl15.dll.
            let _ = fs::rename(&original, &proxy);
        }
        return Err(e);
    }
    Ok(ProxyChange::Installed)
}

fn restore(client_dir: &Path) -> io::Result<ProxyChange> {
    let (proxy, original) = (client_dir.join(PROXY_DLL), client_dir.join(ORIGINAL_DLL));
    let ours = match read_optional(&proxy)? {
        Some(dll) => contains(&dll, ARADGATE_PROXY_MARKER),
        None => true,
    };
    if !ours || !original.is_file() {
        return Ok(ProxyChange::None);
    }
    fs::rename(&original, &proxy)?;
    Ok(ProxyChange::Restored)
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fsutil::testdir::TestDir;

    const INTEL: &[u8] = b"MZ Intel JPEG Library";
    const V1: &[u8] = b"MZ v1 ARADGATE_IJL15_PROXY code";
    const V2: &[u8] = b"MZ v2 ARADGATE_IJL15_PROXY code";
    const V0: &[u8] = b"MZ v0 ijl15_orig.dll is missing\0";

    struct Client(TestDir);

    impl Client {
        fn new(proxy: Option<&[u8]>, original: Option<&[u8]>, staged: Option<&[u8]>) -> Self {
            let client = Self(TestDir::new());
            fs::create_dir(client.0.path().join("aradgate")).unwrap();
            for (name, data) in [
                (PROXY_DLL, proxy),
                (ORIGINAL_DLL, original),
                ("aradgate/assist_x86.dll", staged),
            ] {
                if let Some(data) = data {
                    client.write(name, data);
                }
            }
            client
        }

        fn write(&self, name: &str, data: &[u8]) {
            fs::write(self.0.path().join(name), data).unwrap();
        }

        fn sync(&self, needed: bool) -> io::Result<ProxyChange> {
            sync(self.0.path(), &self.0.path().join("aradgate"), needed)
        }

        #[track_caller]
        fn assert_files(&self, proxy: Option<&[u8]>, original: Option<&[u8]>) {
            let read = |name| fs::read(self.0.path().join(name)).ok();
            assert_eq!(read(PROXY_DLL).as_deref(), proxy, "{PROXY_DLL}");
            assert_eq!(read(ORIGINAL_DLL).as_deref(), original, "{ORIGINAL_DLL}");
            let known = [PROXY_DLL, ORIGINAL_DLL, "aradgate"];
            for entry in fs::read_dir(self.0.path()).unwrap() {
                let name = entry.unwrap().file_name();
                assert!(known.iter().any(|k| name == *k), "left over: {name:?}");
            }
        }
    }

    #[test]
    fn first_run_keeps_the_original_library() {
        let c = Client::new(Some(INTEL), None, Some(V1));
        assert!(!is_installed(c.0.path()));
        assert_eq!(c.sync(true).unwrap(), ProxyChange::Installed);
        c.assert_files(Some(V1), Some(INTEL));
        assert!(is_installed(c.0.path()));
        for _ in 0..2 {
            assert_eq!(c.sync(true).unwrap(), ProxyChange::None);
            c.assert_files(Some(V1), Some(INTEL));
        }
    }

    #[test]
    fn client_without_the_library_gets_ours() {
        let c = Client::new(None, None, Some(V1));
        assert_eq!(c.sync(true).unwrap(), ProxyChange::Installed);
        c.assert_files(Some(V1), None);
        assert_eq!(c.sync(false).unwrap(), ProxyChange::None);
        c.assert_files(Some(V1), None);
    }

    #[test]
    fn update_replaces_only_our_dll() {
        let c = Client::new(Some(INTEL), None, Some(V1));
        c.sync(true).unwrap();
        c.write("aradgate/assist_x86.dll", V2);
        assert_eq!(c.sync(true).unwrap(), ProxyChange::Installed);
        c.assert_files(Some(V2), Some(INTEL));
    }

    #[test]
    fn existing_original_is_never_overwritten() {
        let c = Client::new(Some(b"MZ repaired"), Some(INTEL), Some(V1));
        assert_eq!(c.sync(true).unwrap(), ProxyChange::Installed);
        c.assert_files(Some(V1), Some(INTEL));
    }

    #[test]
    fn upgrade_from_1_0() {
        let c = Client::new(Some(V0), Some(INTEL), Some(V1));
        assert!(!is_installed(c.0.path()), "1.0 cannot decrypt");
        c.sync(true).unwrap();
        c.assert_files(Some(V1), Some(INTEL));
        let c = Client::new(Some(V0), None, Some(V1));
        c.sync(true).unwrap();
        c.assert_files(Some(V1), None);
    }

    #[test]
    fn switching_off_and_on_again() {
        let c = Client::new(Some(INTEL), None, Some(V1));
        c.sync(true).unwrap();
        assert_eq!(c.sync(false).unwrap(), ProxyChange::Restored);
        c.assert_files(Some(INTEL), None);
        assert_eq!(c.sync(false).unwrap(), ProxyChange::None);
        c.assert_files(Some(INTEL), None);
        assert_eq!(c.sync(true).unwrap(), ProxyChange::Installed);
        c.assert_files(Some(V1), Some(INTEL));
    }

    #[test]
    fn switched_off_leaves_foreign_files_alone() {
        for (proxy, original) in [
            (Some(INTEL), None),
            (Some(INTEL), Some(&b"MZ other"[..])),
            (Some(V0), Some(INTEL)),
            (None, None),
        ] {
            let c = Client::new(proxy, original, Some(V1));
            assert_eq!(c.sync(false).unwrap(), ProxyChange::None);
            c.assert_files(proxy, original);
        }
    }

    #[test]
    fn interrupted_installation_is_completed_or_undone() {
        let c = Client::new(None, Some(INTEL), Some(V1));
        c.sync(true).unwrap();
        c.assert_files(Some(V1), Some(INTEL));
        let c = Client::new(None, Some(INTEL), Some(V1));
        assert_eq!(c.sync(false).unwrap(), ProxyChange::Restored);
        c.assert_files(Some(INTEL), None);
    }

    #[test]
    fn without_a_staged_dll_nothing_changes() {
        for (proxy, original) in [(Some(INTEL), None), (Some(V0), Some(INTEL)), (None, None)] {
            let c = Client::new(proxy, original, None);
            assert_eq!(c.sync(true).unwrap(), ProxyChange::None);
            c.assert_files(proxy, original);
        }
        let c = Client::new(Some(V0), Some(INTEL), None);
        assert_eq!(
            sync(c.0.path(), c.0.path(), true).unwrap(),
            ProxyChange::None
        );
        c.assert_files(Some(V0), Some(INTEL));
    }

    #[test]
    fn damaged_staged_dll_is_not_installed() {
        for staged in [&b""[..], b"MZ truncated"] {
            let c = Client::new(Some(INTEL), None, Some(staged));
            let error = c.sync(true).unwrap_err();
            assert_eq!(error.kind(), io::ErrorKind::InvalidData);
            c.assert_files(Some(INTEL), None);
        }
    }

    #[test]
    fn failed_installation_puts_the_original_back() {
        let c = Client::new(Some(INTEL), None, Some(V1));
        let blocker = c.0.path().join("ijl15.dll.tmp");
        fs::create_dir(&blocker).unwrap();
        assert!(c.sync(true).is_err());
        fs::remove_dir(&blocker).unwrap();
        c.assert_files(Some(INTEL), None);
    }

    #[test]
    fn marker_matches_the_assist_module() {
        let source = include_bytes!("../../assist/src/dllmain.c");
        assert!(contains(source, ARADGATE_PROXY_MARKER));
    }
}
