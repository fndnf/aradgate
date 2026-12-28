use std::fs;
use std::io::{self, Write};
use std::path::{Path, PathBuf};

pub fn write_atomic(path: &Path, contents: &[u8]) -> io::Result<()> {
    let tmp = with_suffix(path, ".tmp");
    let result = (|| {
        let mut file = fs::File::create(&tmp)?;
        file.write_all(contents)?;
        file.sync_all()?;
        drop(file);
        fs::rename(&tmp, path)
    })();
    if result.is_err() {
        let _ = fs::remove_file(&tmp);
    }
    result
}

pub fn with_suffix(path: &Path, suffix: &str) -> PathBuf {
    let mut name = path.as_os_str().to_owned();
    name.push(suffix);
    PathBuf::from(name)
}

pub fn resolve_inside(root: &Path, relative: &str) -> Option<PathBuf> {
    let normalized = relative.replace('\\', "/");
    let mut out = root.to_path_buf();
    for part in normalized.split('/') {
        let forbidden = part
            .chars()
            .any(|c| c.is_control() || matches!(c, ':' | '*' | '?' | '"' | '<' | '>' | '|'));
        if part.is_empty()
            || forbidden
            || part.ends_with('.')
            || part.ends_with(' ')
            || is_device_name(part)
        {
            return None;
        }
        out.push(part);
    }
    Some(out)
}

fn is_device_name(part: &str) -> bool {
    let stem = part.split('.').next().unwrap_or("").trim_end();
    let stem = stem.to_ascii_uppercase();
    if matches!(stem.as_str(), "CON" | "PRN" | "AUX" | "NUL") {
        return true;
    }
    let digit = stem
        .strip_prefix("COM")
        .or_else(|| stem.strip_prefix("LPT"));
    digit.is_some_and(|d| d.len() == 1 && d.as_bytes()[0].is_ascii_digit())
}

pub fn strip_bom(text: &str) -> &str {
    text.strip_prefix('\u{feff}').unwrap_or(text)
}

#[cfg(test)]
pub mod testdir {
    use std::path::{Path, PathBuf};
    use std::sync::atomic::{AtomicU32, Ordering};

    static NEXT: AtomicU32 = AtomicU32::new(0);

    pub struct TestDir(PathBuf);

    #[allow(clippy::new_without_default)]
    impl TestDir {
        pub fn new() -> Self {
            let name = format!(
                "aradgate-launcher-test-{}-{}",
                std::process::id(),
                NEXT.fetch_add(1, Ordering::Relaxed)
            );
            let path = std::env::temp_dir().join(name);
            std::fs::create_dir_all(&path).unwrap();
            Self(path)
        }

        pub fn path(&self) -> &Path {
            &self.0
        }
    }

    impl Drop for TestDir {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }
}

#[cfg(test)]
mod tests {
    use super::testdir::TestDir;
    use super::*;

    #[test]
    fn atomic_write_replaces_and_cleans_up() {
        let dir = TestDir::new();
        let path = dir.path().join("a.txt");
        write_atomic(&path, b"one").unwrap();
        write_atomic(&path, b"two").unwrap();
        assert_eq!(fs::read(&path).unwrap(), b"two");
        assert_eq!(fs::read_dir(dir.path()).unwrap().count(), 1);
    }

    #[test]
    fn resolves_normal_relative_paths() {
        let root = Path::new("root");
        assert_eq!(
            resolve_inside(root, "Script.pvf"),
            Some(root.join("Script.pvf"))
        );
        assert_eq!(
            resolve_inside(root, "ImagePacks2\\a.NPK"),
            Some(root.join("ImagePacks2").join("a.NPK"))
        );
        assert!(resolve_inside(root, "common.dat").is_some());
        assert!(resolve_inside(root, "补丁/说明.txt").is_some());
    }

    #[test]
    fn rejects_escaping_and_special_paths() {
        let bad = [
            "",
            ".",
            "..",
            "../x",
            "a/../x",
            "a/..",
            "/etc/x",
            "\\\\srv\\share",
            "C:\\x",
            "C:x",
            "a//b",
            "a/",
            "x.txt:ads",
            "NUL",
            "con.txt",
            "COM1",
            "lpt9.dll",
            "x.",
            "x ",
            "a\nb",
        ];
        for path in bad {
            assert_eq!(resolve_inside(Path::new("root"), path), None, "{path:?}");
        }
    }
}
