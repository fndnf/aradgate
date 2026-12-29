//! Tells the player how well their game executable is known to work. This is a hint only:
//! repacks of the same client have different hashes, so an unknown one may work just as well.
//! The hashes are explained in docs/client-compatibility.md.

use std::path::Path;

use crate::gateway::{sha256_file, GatewayError};

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Compatibility {
    Candidate,
    Untested,
    KnownIssues,
}

const KNOWN: [(&str, Compatibility); 2] = [
    (
        "ffda02ab06527a4e49aa3dac210e6e0f128ac4253379c13847c4d635cc1be82d",
        Compatibility::Candidate,
    ),
    // packet_begin is patched, so the assist module keeps every feature that sends packets off.
    (
        "4b4b7c62f0de3e1ebcfd97ee1bbf66805600d90eae3b5b3818eab1c5bc381e68",
        Compatibility::KnownIssues,
    ),
];

impl Compatibility {
    pub fn of_file(executable: &Path) -> Result<Self, GatewayError> {
        sha256_file(executable).map(|sha256| Self::of_hash(&sha256))
    }

    fn of_hash(sha256: &str) -> Self {
        KNOWN
            .iter()
            .find(|(known, _)| known.eq_ignore_ascii_case(sha256))
            .map_or(Self::Untested, |&(_, compatibility)| compatibility)
    }

    pub fn describe(self) -> &'static str {
        match self {
            Self::Candidate => "游戏客户端：候选推荐版本",
            Self::Untested => "游戏客户端：未测试的版本，仍可尝试登录",
            Self::KnownIssues => "游戏客户端：已知有兼容问题，部分内辅功能可能不可用",
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fsutil::testdir::TestDir;

    #[test]
    fn known_hashes_are_complete_and_unique() {
        for (i, (hash, compatibility)) in KNOWN.iter().enumerate() {
            assert_eq!(hash.len(), 64);
            assert!(hash.bytes().all(|b| b.is_ascii_hexdigit()));
            assert!(KNOWN[..i].iter().all(|(other, _)| other != hash));
            assert_eq!(Compatibility::of_hash(hash), *compatibility);
            assert_eq!(Compatibility::of_hash(&hash.to_uppercase()), *compatibility);
        }
    }

    #[test]
    fn known_hashes_are_documented() {
        let path = Path::new(env!("CARGO_MANIFEST_DIR")).join("../../docs/client-compatibility.md");
        let document = std::fs::read_to_string(path).unwrap();
        for (hash, _) in KNOWN {
            assert!(document.contains(hash), "{hash} is not documented");
        }
    }

    #[test]
    fn other_files_are_untested_and_missing_ones_an_error() {
        let dir = TestDir::new();
        let path = dir.path().join("DNF.exe");
        assert!(Compatibility::of_file(&path).is_err());
        std::fs::write(&path, b"repack").unwrap();
        assert_eq!(
            Compatibility::of_file(&path).unwrap(),
            Compatibility::Untested
        );
    }
}
