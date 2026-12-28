use std::ffi::OsStr;
use std::os::windows::ffi::OsStrExt;

pub fn wide(text: impl AsRef<OsStr>) -> Vec<u16> {
    text.as_ref().encode_wide().chain(Some(0)).collect()
}
