use std::ffi::c_void;
use std::mem::size_of;
use std::ptr::{null, null_mut};

use windows_sys::Win32::Foundation::GetLastError;
use windows_sys::Win32::Networking::WinHttp::*;

use crate::gateway::{ChunkSink, GatewayError, HttpRequest, HttpTransport};
use crate::wide::wide;

const USER_AGENT: &str = concat!("AradGate-Launcher/", env!("CARGO_PKG_VERSION"));

const CONNECT_TIMEOUT_MS: i32 = 10_000;
const TRANSFER_TIMEOUT_MS: i32 = 30_000;

struct Handle(*mut c_void);

impl Handle {
    fn new(raw: *mut c_void) -> Result<Self, GatewayError> {
        if raw.is_null() {
            Err(last_error())
        } else {
            Ok(Self(raw))
        }
    }
}

impl Drop for Handle {
    fn drop(&mut self) {
        unsafe { WinHttpCloseHandle(self.0) };
    }
}

pub struct WinHttpTransport {
    session: Handle,
}

// SAFETY: WinHTTP session handles may be used from any thread concurrently.
unsafe impl Send for WinHttpTransport {}
unsafe impl Sync for WinHttpTransport {}

impl WinHttpTransport {
    pub fn new() -> Result<Self, GatewayError> {
        let agent = wide(USER_AGENT);
        unsafe {
            let open = |access| WinHttpOpen(agent.as_ptr(), access, null(), null(), 0);
            let mut raw = open(WINHTTP_ACCESS_TYPE_AUTOMATIC_PROXY);
            if raw.is_null() {
                raw = open(WINHTTP_ACCESS_TYPE_NO_PROXY);
            }
            let session = Handle::new(raw)?;
            check(WinHttpSetTimeouts(
                session.0,
                CONNECT_TIMEOUT_MS,
                CONNECT_TIMEOUT_MS,
                TRANSFER_TIMEOUT_MS,
                TRANSFER_TIMEOUT_MS,
            ))?;
            Ok(Self { session })
        }
    }
}

impl HttpTransport for WinHttpTransport {
    fn send(&self, request: &HttpRequest, sink: &mut ChunkSink) -> Result<u16, GatewayError> {
        let host = wide(&request.url.host);
        let path = wide(&request.url.path);
        let method = wide(request.method);
        let flags = if request.url.secure {
            WINHTTP_FLAG_SECURE
        } else {
            0
        };
        let body_len = u32::try_from(request.body.len()).expect("request bodies are small");

        unsafe {
            let connection = Handle::new(WinHttpConnect(
                self.session.0,
                host.as_ptr(),
                request.url.port,
                0,
            ))?;
            let http = Handle::new(WinHttpOpenRequest(
                connection.0,
                method.as_ptr(),
                path.as_ptr(),
                null(),
                null(),
                null(),
                flags,
            ))?;

            for (name, value) in &request.headers {
                let header = wide(format!("{name}: {value}"));
                check(WinHttpAddRequestHeaders(
                    http.0,
                    header.as_ptr(),
                    u32::MAX,
                    WINHTTP_ADDREQ_FLAG_ADD | WINHTTP_ADDREQ_FLAG_REPLACE,
                ))?;
            }

            let body = if body_len == 0 {
                null()
            } else {
                request.body.as_ptr().cast()
            };
            check(WinHttpSendRequest(
                http.0,
                null(),
                0,
                body,
                body_len,
                body_len,
                0,
            ))?;
            check(WinHttpReceiveResponse(http.0, null_mut()))?;

            let mut status = 0u32;
            let mut status_len = size_of::<u32>() as u32;
            check(WinHttpQueryHeaders(
                http.0,
                WINHTTP_QUERY_STATUS_CODE | WINHTTP_QUERY_FLAG_NUMBER,
                null(),
                (&mut status as *mut u32).cast(),
                &mut status_len,
                null_mut(),
            ))?;
            let status = status as u16;

            let mut buffer = vec![0u8; 64 * 1024];
            loop {
                let mut read = 0;
                check(WinHttpReadData(
                    http.0,
                    buffer.as_mut_ptr().cast(),
                    buffer.len() as u32,
                    &mut read,
                ))?;
                if read == 0 {
                    return Ok(status);
                }
                sink(status, &buffer[..read as usize])?;
            }
        }
    }
}

fn check(ok: i32) -> Result<(), GatewayError> {
    if ok != 0 {
        Ok(())
    } else {
        Err(last_error())
    }
}

fn last_error() -> GatewayError {
    let code = unsafe { GetLastError() };
    let reason = match code {
        ERROR_WINHTTP_TIMEOUT => "连接超时",
        ERROR_WINHTTP_NAME_NOT_RESOLVED => "无法解析网关域名",
        ERROR_WINHTTP_CANNOT_CONNECT => "无法建立连接",
        ERROR_WINHTTP_CONNECTION_ERROR => "连接中断",
        ERROR_WINHTTP_SECURE_FAILURE => "HTTPS 证书校验失败",
        ERROR_WINHTTP_INVALID_SERVER_RESPONSE => "服务器响应无效",
        _ => "网络错误",
    };
    GatewayError::Unreachable(format!("{reason}，代码 {code}"))
}
