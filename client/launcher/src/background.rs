//! The picture on the left side of the window: the server owner can replace the built-in one.

use std::fs;
use std::io;
use std::path::Path;

use crate::fsutil::write_atomic;
use crate::gateway::{sha256_hex, GatewayClient, GatewayError};

pub const BACKGROUND_FILE: &str = "background.img";

pub fn load(dir: &Path) -> Option<Vec<u8>> {
    fs::read(dir.join(BACKGROUND_FILE)).ok()
}

#[derive(Debug, PartialEq, Eq)]
pub enum Change {
    None,
    BuiltIn,
    Custom(Vec<u8>),
}

/// Brings the local copy in line with the hash published by the gateway: `None` comes from a
/// gateway that predates custom backgrounds, an empty hash stands for the built-in picture.
pub fn sync(
    client: &GatewayClient,
    dir: &Path,
    published: Option<&str>,
) -> Result<Change, GatewayError> {
    let Some(published) = published else {
        return Ok(Change::None);
    };
    let path = dir.join(BACKGROUND_FILE);
    if published.is_empty() {
        return Ok(match fs::remove_file(&path) {
            Err(e) if e.kind() == io::ErrorKind::NotFound => Change::None,
            _ => Change::BuiltIn,
        });
    }
    if load(dir).is_some_and(|data| sha256_hex(&data).eq_ignore_ascii_case(published)) {
        return Ok(Change::None);
    }
    let data = client.background(published)?;
    // Without a local copy, the picture is merely downloaded again next time.
    let _ = write_atomic(&path, &data);
    Ok(Change::Custom(data))
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::fsutil::testdir::TestDir;
    use crate::gateway::{BaseUrl, ChunkSink, HttpRequest, HttpTransport};
    use std::sync::Arc;

    struct Picture(&'static [u8]);

    impl HttpTransport for Picture {
        fn send(&self, request: &HttpRequest, sink: &mut ChunkSink) -> Result<u16, GatewayError> {
            assert_eq!(request.url.path, "/api/v1/gateway/background");
            sink(200, self.0)?;
            Ok(200)
        }
    }

    fn client(picture: &'static [u8]) -> GatewayClient {
        let base = BaseUrl::parse("http://gate.example.com").unwrap();
        GatewayClient::new(base, Arc::new(Picture(picture)))
    }

    #[test]
    fn follows_the_gateway() {
        let dir = TestDir::new();
        let sync = |picture, published| super::sync(&client(picture), dir.path(), published);
        let first = sha256_hex(b"first");

        assert_eq!(sync(b"", Some("")).unwrap(), Change::None);
        assert_eq!(
            sync(b"first", Some(&first)).unwrap(),
            Change::Custom(b"first".into())
        );
        assert_eq!(load(dir.path()).unwrap(), b"first");
        assert_eq!(sync(b"unused", Some(&first)).unwrap(), Change::None);
        assert_eq!(sync(b"unused", None).unwrap(), Change::None);

        let second = sha256_hex(b"second");
        assert!(matches!(
            sync(b"tampered", Some(&second)),
            Err(GatewayError::Integrity(_))
        ));
        assert_eq!(load(dir.path()).unwrap(), b"first");
        assert_eq!(
            sync(b"second", Some(&second)).unwrap(),
            Change::Custom(b"second".into())
        );

        assert_eq!(sync(b"", Some("")).unwrap(), Change::BuiltIn);
        assert_eq!(load(dir.path()), None);
    }
}
