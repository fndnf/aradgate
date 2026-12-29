use std::cell::{Cell, RefCell};
use std::ffi::c_void;
use std::mem::{size_of, zeroed};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::ptr::{null, null_mut};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

use windows_sys::Win32::Foundation::{HWND, LPARAM, LRESULT, RECT, WPARAM};
use windows_sys::Win32::Graphics::Gdi::*;
use windows_sys::Win32::System::LibraryLoader::GetModuleHandleW;
use windows_sys::Win32::UI::Controls::*;
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{EnableWindow, SetFocus, VK_ESCAPE};
use windows_sys::Win32::UI::WindowsAndMessaging::*;

use crate::assist_ini::{key_name, selectable_keys, AssistConfig, Hotkey, Switch, ASSIST_FILE};
use crate::config::{data_dir, LauncherConfig, LauncherState, STATE_FILE};
use crate::game_client::Compatibility;
use crate::gateway::{
    BaseUrl, GatewayClient, GatewayConfig, GatewayError, PlayerCharacter, RedeemResult,
    UpdatePhase, UpdateProgress,
};
use crate::launch;
use crate::wide::wide;
use crate::winhttp::WinHttpTransport;

const APP_TITLE: &str = "AradGate 登录器";
const WM_APP_EVENT: u32 = WM_APP + 1;

// IsDialogMessageW maps Enter to IDOK and Esc to IDCANCEL.
const ID_OK: u16 = IDOK as u16;
const ID_CANCEL: u16 = IDCANCEL as u16;

const SS_NOPREFIX: u32 = 0x80;

pub fn run(client_dir: PathBuf) -> ExitCode {
    let fail = |message: &str| {
        message_box(null_mut(), message, MB_ICONERROR);
        ExitCode::FAILURE
    };
    let data_dir = data_dir(&client_dir);
    let config = match LauncherConfig::load(&data_dir) {
        Ok(config) => config,
        Err(e) => return fail(&e.to_string()),
    };
    let transport = match WinHttpTransport::new() {
        Ok(transport) => Arc::new(transport),
        Err(e) => return fail(&e.to_string()),
    };
    let base = BaseUrl::parse(&config.gateway_url).expect("validated by LauncherConfig::parse");
    let client = GatewayClient::new(base, transport);

    let ui = Ui::init();
    let app = MainWindow {
        state: RefCell::new(LauncherState::load(&data_dir)),
        ui: &ui,
        client_dir,
        data_dir,
        config,
        client,
        busy: Cell::new(Busy::Idle),
        update: RefCell::new(UpdateJob::default()),
    };
    app.run();
    ExitCode::SUCCESS
}

enum Event {
    Config(Result<GatewayConfig, GatewayError>),
    GameClient(Option<Compatibility>),
    Login(Result<(), String>),
    UpdateProgress(u32, UpdateProgress),
    UpdateDone(u32, Result<Option<usize>, GatewayError>),
    Account(Result<(), GatewayError>),
    Characters(Result<Vec<PlayerCharacter>, GatewayError>),
    Redeem(Result<RedeemResult, GatewayError>),
}

#[derive(Clone, Copy)]
struct EventTarget(isize);

impl EventTarget {
    fn post(self, event: Event) {
        let raw = Box::into_raw(Box::new(event));
        // SAFETY: `window_proc` takes ownership of `raw`, unless posting fails.
        unsafe {
            if PostMessageW(self.0 as HWND, WM_APP_EVENT, 0, raw as LPARAM) == 0 {
                drop(Box::from_raw(raw));
            }
        }
    }
}

fn spawn(hwnd: HWND, work: impl FnOnce(EventTarget) + Send + 'static) {
    let target = EventTarget(hwnd as isize);
    std::thread::spawn(move || work(target));
}

// Win32 re-enters the window procedure freely: methods take `&self` and must keep
// `RefCell` borrows short.
trait Window {
    fn command(&self, hwnd: HWND, id: u16, code: u32);
    fn event(&self, hwnd: HWND, event: Event);
    fn closing(&self, _hwnd: HWND) {}
    fn may_close(&self) -> bool {
        true
    }
}

struct Ui {
    font: HFONT,
    title_font: HFONT,
    dpi: i32,
}

const CLASS_NAME: &str = "AradGateLauncherWindow";

impl Ui {
    fn init() -> Self {
        unsafe {
            let controls = INITCOMMONCONTROLSEX {
                dwSize: size_of::<INITCOMMONCONTROLSEX>() as u32,
                dwICC: ICC_STANDARD_CLASSES | ICC_PROGRESS_CLASS,
            };
            InitCommonControlsEx(&controls);

            let class_name = wide(CLASS_NAME);
            let class = WNDCLASSEXW {
                cbSize: size_of::<WNDCLASSEXW>() as u32,
                lpfnWndProc: Some(window_proc),
                hInstance: GetModuleHandleW(null()),
                hIcon: LoadIconW(null_mut(), IDI_APPLICATION),
                hCursor: LoadCursorW(null_mut(), IDC_ARROW),
                hbrBackground: GetSysColorBrush(COLOR_WINDOW),
                lpszClassName: class_name.as_ptr(),
                ..zeroed()
            };
            RegisterClassExW(&class);

            let screen = GetDC(null_mut());
            let dpi = GetDeviceCaps(screen, LOGPIXELSY as i32);
            let face = pick_font_face(screen);
            ReleaseDC(null_mut(), screen);
            Self {
                font: create_font(face, 9, dpi, FW_NORMAL),
                title_font: create_font(face, 16, dpi, FW_BOLD),
                dpi,
            }
        }
    }

    fn scale(&self, value: i32) -> i32 {
        (value * self.dpi + 48) / 96
    }

    /// # Safety
    /// `*window` must outlive the returned window, which keeps a raw pointer to it.
    unsafe fn create_window(
        &self,
        owner: HWND,
        title: &str,
        size: (i32, i32),
        window: *const &dyn Window,
    ) -> HWND {
        let mut style = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_CLIPCHILDREN;
        if owner.is_null() {
            style |= WS_MINIMIZEBOX;
        }
        let ex_style = if owner.is_null() {
            WS_EX_APPWINDOW
        } else {
            WS_EX_DLGMODALFRAME
        };

        let mut frame = RECT {
            left: 0,
            top: 0,
            right: self.scale(size.0),
            bottom: self.scale(size.1),
        };
        AdjustWindowRectEx(&mut frame, style, 0, ex_style);
        let (width, height) = (frame.right - frame.left, frame.bottom - frame.top);

        let mut area: RECT = zeroed();
        if owner.is_null() || GetWindowRect(owner, &mut area) == 0 {
            SystemParametersInfoW(SPI_GETWORKAREA, 0, (&mut area as *mut RECT).cast(), 0);
        }
        CreateWindowExW(
            ex_style,
            wide(CLASS_NAME).as_ptr(),
            wide(title).as_ptr(),
            style,
            (area.left + area.right - width) / 2,
            ((area.top + area.bottom - height) / 2).max(0),
            width,
            height,
            owner,
            null_mut(),
            GetModuleHandleW(null()),
            window as *const c_void,
        )
    }

    fn run_modal(
        &self,
        owner: HWND,
        title: &str,
        size: (i32, i32),
        window: &dyn Window,
        build: impl FnOnce(&Builder),
    ) {
        unsafe {
            let hwnd = self.create_window(owner, title, size, &window);
            if hwnd.is_null() {
                return;
            }
            build(&Builder {
                ui: self,
                parent: hwnd,
            });
            EnableWindow(owner, 0);
            ShowWindow(hwnd, SW_SHOW);

            let mut msg: MSG = zeroed();
            while IsWindow(hwnd) != 0 {
                if GetMessageW(&mut msg, null_mut(), 0, 0) <= 0 {
                    DestroyWindow(hwnd);
                    PostQuitMessage(0); // GetMessageW consumed WM_QUIT; repost it for the main loop
                    return;
                }
                if IsDialogMessageW(hwnd, &msg) == 0 {
                    TranslateMessage(&msg);
                    DispatchMessageW(&msg);
                }
            }
        }
    }
}

unsafe extern "system" fn window_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
) -> LRESULT {
    if msg == WM_NCCREATE {
        let create = &*(lparam as *const CREATESTRUCTW);
        SetWindowLongPtrW(hwnd, GWLP_USERDATA, create.lpCreateParams as isize);
    }
    let slot = GetWindowLongPtrW(hwnd, GWLP_USERDATA) as *const &dyn Window;
    if slot.is_null() {
        return DefWindowProcW(hwnd, msg, wparam, lparam);
    }
    let window: &dyn Window = *slot;

    match msg {
        WM_COMMAND => {
            window.command(
                hwnd,
                (wparam & 0xFFFF) as u16,
                (wparam >> 16) as u32 & 0xFFFF,
            );
            0
        }
        WM_APP_EVENT => {
            let event = Box::from_raw(lparam as *mut Event);
            window.event(hwnd, *event);
            0
        }
        // Read-only edits send WM_CTLCOLORSTATIC, not WM_CTLCOLOREDIT.
        WM_CTLCOLORSTATIC | WM_CTLCOLORBTN => {
            let hdc = wparam as HDC;
            SetBkColor(hdc, GetSysColor(COLOR_WINDOW));
            SetTextColor(hdc, GetSysColor(COLOR_WINDOWTEXT));
            GetSysColorBrush(COLOR_WINDOW) as LRESULT
        }
        WM_CLOSE if !window.may_close() => 0,
        WM_CLOSE => {
            window.closing(hwnd);
            // With the owner still disabled, Windows would activate another program.
            let owner = GetWindow(hwnd, GW_OWNER);
            if !owner.is_null() {
                EnableWindow(owner, 1);
            }
            DestroyWindow(hwnd);
            0
        }
        WM_DESTROY => {
            if GetWindow(hwnd, GW_OWNER).is_null() {
                PostQuitMessage(0);
            } else {
                PostMessageW(null_mut(), WM_NULL, 0, 0); // GetMessageW would keep the modal loop blocked
            }
            0
        }
        WM_NCDESTROY => {
            SetWindowLongPtrW(hwnd, GWLP_USERDATA, 0);
            DefWindowProcW(hwnd, msg, wparam, lparam)
        }
        _ => DefWindowProcW(hwnd, msg, wparam, lparam),
    }
}

unsafe fn pick_font_face(screen: HDC) -> &'static str {
    const PREFERRED: &str = "Microsoft YaHei UI";
    let font = create_font(PREFERRED, 9, 96, FW_NORMAL);
    let previous = SelectObject(screen, font);
    let mut name = [0u16; 64];
    let len = GetTextFaceW(screen, name.len() as i32, name.as_mut_ptr());
    SelectObject(screen, previous);
    DeleteObject(font);

    let actual = String::from_utf16_lossy(&name[..(len.max(1) - 1) as usize]);
    // Chinese Windows may report the localized family name.
    if actual == PREFERRED || actual == "微软雅黑 UI" {
        PREFERRED
    } else {
        "Segoe UI"
    }
}

unsafe fn create_font(face: &str, points: i32, dpi: i32, weight: u32) -> HFONT {
    CreateFontW(
        -(points * dpi + 36) / 72,
        0,
        0,
        0,
        weight as i32,
        0,
        0,
        0,
        DEFAULT_CHARSET as _,
        OUT_DEFAULT_PRECIS as _,
        CLIP_DEFAULT_PRECIS as _,
        CLEARTYPE_QUALITY as _,
        0,
        wide(face).as_ptr(),
    )
}

type Bounds = (i32, i32, i32, i32);

struct Builder<'a> {
    ui: &'a Ui,
    parent: HWND,
}

impl Builder<'_> {
    fn control(&self, class: &str, text: &str, style: u32, ex: u32, id: u16, b: Bounds) -> HWND {
        let s = |v| self.ui.scale(v);
        unsafe {
            let hwnd = CreateWindowExW(
                ex,
                wide(class).as_ptr(),
                wide(text).as_ptr(),
                WS_CHILD | WS_VISIBLE | style,
                s(b.0),
                s(b.1),
                s(b.2),
                s(b.3),
                self.parent,
                id as usize as HMENU,
                GetModuleHandleW(null()),
                null(),
            );
            SendMessageW(hwnd, WM_SETFONT, self.ui.font as WPARAM, 1);
            hwnd
        }
    }

    fn label(&self, id: u16, text: &str, b: Bounds) -> HWND {
        self.control("STATIC", text, SS_NOPREFIX, 0, id, b)
    }

    fn edit(&self, id: u16, extra: u32, b: Bounds) -> HWND {
        let style = WS_TABSTOP | ES_AUTOHSCROLL as u32 | extra;
        let hwnd = self.control("EDIT", "", style, WS_EX_CLIENTEDGE, id, b);
        send(hwnd, EM_SETLIMITTEXT, 64, 0);
        hwnd
    }

    fn checkbox(&self, id: u16, text: &str, b: Bounds) {
        self.control(
            "BUTTON",
            text,
            WS_TABSTOP | BS_AUTOCHECKBOX as u32,
            0,
            id,
            b,
        );
    }

    fn button(&self, id: u16, text: &str, b: Bounds) {
        let kind = if id == ID_OK {
            BS_DEFPUSHBUTTON
        } else {
            BS_PUSHBUTTON
        };
        self.control("BUTTON", text, WS_TABSTOP | kind as u32, 0, id, b);
    }
}

fn send(hwnd: HWND, msg: u32, wparam: WPARAM, lparam: LPARAM) -> LRESULT {
    unsafe { SendMessageW(hwnd, msg, wparam, lparam) }
}

fn item(hwnd: HWND, id: u16) -> HWND {
    unsafe { GetDlgItem(hwnd, id.into()) }
}

fn set_text(hwnd: HWND, id: u16, text: &str) {
    unsafe { SetWindowTextW(item(hwnd, id), wide(text).as_ptr()) };
}

fn text(hwnd: HWND, id: u16) -> String {
    let control = item(hwnd, id);
    unsafe {
        let mut buffer = vec![0u16; GetWindowTextLengthW(control) as usize + 1];
        let len = GetWindowTextW(control, buffer.as_mut_ptr(), buffer.len() as i32);
        String::from_utf16_lossy(&buffer[..len as usize])
    }
}

fn is_checked(hwnd: HWND, id: u16) -> bool {
    send(item(hwnd, id), BM_GETCHECK, 0, 0) == BST_CHECKED as LRESULT
}

fn set_checked(hwnd: HWND, id: u16, on: bool) {
    send(item(hwnd, id), BM_SETCHECK, on as WPARAM, 0);
}

fn enable(hwnd: HWND, id: u16, on: bool) {
    unsafe { EnableWindow(item(hwnd, id), on.into()) };
}

fn focus(hwnd: HWND, id: u16) {
    unsafe { SetFocus(item(hwnd, id)) };
}

fn close(hwnd: HWND) {
    unsafe { PostMessageW(hwnd, WM_CLOSE, 0, 0) };
}

fn message_box(owner: HWND, message: &str, icon: u32) {
    unsafe {
        MessageBoxW(
            owner,
            wide(message).as_ptr(),
            wide(APP_TITLE).as_ptr(),
            MB_OK | icon,
        )
    };
}

const ID_SERVER_NAME: u16 = 100;
const ID_CHANNELS: u16 = 101;
const ID_ANNOUNCEMENT: u16 = 102;
const ID_USERNAME: u16 = 103;
const ID_PASSWORD: u16 = 104;
const ID_REMEMBER_USERNAME: u16 = 105;
const ID_REMEMBER_PASSWORD: u16 = 106;
const ID_REGISTER: u16 = 107;
const ID_CHANGE_PASSWORD: u16 = 108;
const ID_ASSIST: u16 = 109;
const ID_UPDATE: u16 = 110;
const ID_PROGRESS: u16 = 111;
const ID_STATUS: u16 = 112;
const ID_CDK: u16 = 113;
const ID_GAME_CLIENT: u16 = 114;

const WIDTH: i32 = 440;
const MARGIN: i32 = 24;
const ACTIONS_TOP: i32 = 76 + 146;

const ID_NONE: u16 = 0xFFFF;
const COMBO_HEIGHT_WITH_LIST: i32 = 240;

#[derive(Clone, Copy, PartialEq, Eq)]
enum Busy {
    Idle,
    Login,
    Update,
}

#[derive(Default)]
struct UpdateJob {
    id: u32,
    cancel: Arc<AtomicBool>,
    running: Arc<AtomicBool>,
}

struct MainWindow<'a> {
    ui: &'a Ui,
    client_dir: PathBuf,
    data_dir: PathBuf,
    config: LauncherConfig,
    client: GatewayClient,
    state: RefCell<LauncherState>,
    busy: Cell<Busy>,
    update: RefCell<UpdateJob>,
}

impl MainWindow<'_> {
    fn run(&self) {
        let announcement = self.announcement_height();
        let window: &dyn Window = self;

        unsafe {
            let size = (WIDTH, 338 + announcement);
            let hwnd = self.ui.create_window(null_mut(), APP_TITLE, size, &window);
            if hwnd.is_null() {
                message_box(null_mut(), "无法创建登录器窗口。", MB_ICONERROR);
                return;
            }
            self.build(
                &Builder {
                    ui: self.ui,
                    parent: hwnd,
                },
                announcement,
            );
            self.start(hwnd);
            ShowWindow(hwnd, SW_SHOW);

            let mut msg: MSG = zeroed();
            while GetMessageW(&mut msg, null_mut(), 0, 0) > 0 {
                // A focused multi-line edit answers Esc by closing its parent window.
                if msg.message == WM_KEYDOWN && msg.wParam == VK_ESCAPE as WPARAM {
                    continue;
                }
                if IsDialogMessageW(hwnd, &msg) == 0 {
                    TranslateMessage(&msg);
                    DispatchMessageW(&msg);
                }
            }
        }
    }

    fn build(&self, ui: &Builder, announcement: i32) {
        const X: i32 = MARGIN;
        let inner = WIDTH - 2 * X;

        let title = ui.label(ID_SERVER_NAME, &self.config.server_name, (X, 16, inner, 32));
        send(title, WM_SETFONT, self.ui.title_font as WPARAM, 1);
        ui.label(ID_CHANNELS, "", (X, 50, inner, 18));

        if self.config.announcement_enabled {
            let style = WS_VSCROLL | (ES_MULTILINE | ES_READONLY | ES_AUTOVSCROLL) as u32;
            let bounds = (X, 76, inner, announcement - 12);
            ui.control(
                "EDIT",
                "正在获取公告…",
                style,
                WS_EX_CLIENTEDGE,
                ID_ANNOUNCEMENT,
                bounds,
            );
        }

        let y = 76 + announcement;
        ui.label(ID_NONE, "账号", (X, y + 4, 48, 20));
        ui.edit(ID_USERNAME, 0, (X + 52, y, inner - 52, 26));
        ui.label(ID_NONE, "密码", (X, y + 38, 48, 20));
        ui.edit(
            ID_PASSWORD,
            ES_PASSWORD as u32,
            (X + 52, y + 34, inner - 52, 26),
        );
        ui.checkbox(ID_REMEMBER_USERNAME, "记住账号", (X + 52, y + 66, 100, 22));
        ui.checkbox(ID_REMEMBER_PASSWORD, "记住密码", (X + 160, y + 66, 100, 22));
        ui.button(ID_OK, "登录并启动游戏", (X, y + 98, inner, 38));

        let mut actions = vec![
            (ID_REGISTER, "注册账号"),
            (ID_CHANGE_PASSWORD, "修改密码"),
            (ID_CDK, "CDK 兑换"),
        ];
        if self.config.assist_enabled {
            actions.push((ID_ASSIST, "内辅设置"));
        }
        if self.config.hot_update_enabled {
            actions.push((ID_UPDATE, "检查更新"));
        }
        for (id, label) in actions {
            ui.button(id, label, (X, y + 146, 0, 28));
        }
        self.arrange_actions(ui.parent, true);

        let bar = ui.control(
            "msctls_progress32",
            "",
            0,
            0,
            ID_PROGRESS,
            (X, y + 184, inner, 8),
        );
        send(bar, PBM_SETRANGE32, 0, 1000);
        ui.label(ID_STATUS, "", (X, y + 198, inner, 36));
        ui.label(ID_GAME_CLIENT, "", (X, y + 236, inner, 18));
    }

    fn arrange_actions(&self, hwnd: HWND, cdk: bool) {
        let mut buttons = Vec::new();
        for id in [
            ID_REGISTER,
            ID_CHANGE_PASSWORD,
            ID_CDK,
            ID_ASSIST,
            ID_UPDATE,
        ] {
            let button = item(hwnd, id);
            if button.is_null() {
                continue;
            }
            if id == ID_CDK && !cdk {
                unsafe { ShowWindow(button, SW_HIDE) };
                continue;
            }
            buttons.push(button);
        }
        let s = |v| self.ui.scale(v);
        let y = ACTIONS_TOP + self.announcement_height();
        let count = buttons.len() as i32;
        let width = (WIDTH - 2 * MARGIN - 8 * (count - 1)) / count;
        for (i, button) in (0..).zip(buttons) {
            let x = MARGIN + i * (width + 8);
            unsafe { MoveWindow(button, s(x), s(y), s(width), s(28), 1) };
        }
    }

    fn announcement_height(&self) -> i32 {
        if self.config.announcement_enabled {
            132
        } else {
            0
        }
    }

    fn start(&self, hwnd: HWND) {
        self.set_progress(hwnd, None);
        let state = self.state.borrow().clone();
        set_text(hwnd, ID_USERNAME, state.username.as_deref().unwrap_or(""));
        set_text(hwnd, ID_PASSWORD, state.password.as_deref().unwrap_or(""));
        set_checked(hwnd, ID_REMEMBER_USERNAME, state.remember_username);
        set_checked(hwnd, ID_REMEMBER_PASSWORD, state.remember_password);
        let has_username = state.username.is_some_and(|u| !u.is_empty());
        focus(
            hwnd,
            if has_username {
                ID_PASSWORD
            } else {
                ID_USERNAME
            },
        );

        let client = self.client.clone();
        spawn(hwnd, move |ui| ui.post(Event::Config(client.config())));

        if self.config.hot_update_enabled {
            self.start_update(hwnd);
        } else {
            self.status(hwnd, "请登录");
            let (config, dir) = (self.config.clone(), self.client_dir.clone());
            spawn(hwnd, move |ui| {
                ui.post(Event::GameClient(inspect_game(&config, &dir)))
            });
        }
    }

    fn status(&self, hwnd: HWND, message: &str) {
        set_text(hwnd, ID_STATUS, message);
    }

    fn set_progress(&self, hwnd: HWND, permille: Option<u64>) {
        let bar = item(hwnd, ID_PROGRESS);
        send(bar, PBM_SETPOS, permille.unwrap_or(0) as WPARAM, 0);
        unsafe {
            ShowWindow(
                bar,
                if permille.is_some() {
                    SW_SHOWNA
                } else {
                    SW_HIDE
                },
            )
        };
    }

    fn set_busy(&self, hwnd: HWND, busy: Busy) {
        self.busy.set(busy);
        for id in [
            ID_USERNAME,
            ID_PASSWORD,
            ID_REMEMBER_USERNAME,
            ID_REMEMBER_PASSWORD,
            ID_OK,
            ID_REGISTER,
            ID_CHANGE_PASSWORD,
            ID_CDK,
            ID_ASSIST,
        ] {
            enable(hwnd, id, busy == Busy::Idle);
        }
        enable(hwnd, ID_UPDATE, busy != Busy::Login);
        set_text(
            hwnd,
            ID_UPDATE,
            if busy == Busy::Update {
                "取消更新"
            } else {
                "检查更新"
            },
        );
        if busy == Busy::Idle {
            // Windows drops the keyboard focus when the focused control is disabled.
            let empty = text(hwnd, ID_USERNAME).is_empty();
            focus(hwnd, if empty { ID_USERNAME } else { ID_PASSWORD });
        }
    }

    fn login(&self, hwnd: HWND) {
        let username = text(hwnd, ID_USERNAME).trim().to_owned();
        let password = text(hwnd, ID_PASSWORD);
        if username.is_empty() || password.is_empty() {
            message_box(hwnd, "请输入账号和密码。", MB_ICONWARNING);
            return focus(
                hwnd,
                if username.is_empty() {
                    ID_USERNAME
                } else {
                    ID_PASSWORD
                },
            );
        }
        if let Err(e) = launch::find_game(&self.config, &self.client_dir) {
            return message_box(hwnd, &e.to_string(), MB_ICONERROR);
        }

        self.set_busy(hwnd, Busy::Login);
        self.status(hwnd, "正在登录…");
        let (client, config) = (self.client.clone(), self.config.clone());
        let dir = self.client_dir.clone();
        spawn(hwnd, move |ui| {
            let result = client
                .login(&username, &password)
                .map_err(|e| e.to_string())
                .and_then(|login| {
                    launch::prepare(&client, &config, &dir, login)
                        .and_then(|plan| launch::start(&plan))
                        .map_err(|e| e.to_string())
                });
            ui.post(Event::Login(result));
        });
    }

    fn login_finished(&self, hwnd: HWND, result: Result<(), String>) {
        let state = LauncherState::new(
            text(hwnd, ID_USERNAME).trim(),
            &text(hwnd, ID_PASSWORD),
            is_checked(hwnd, ID_REMEMBER_USERNAME),
            is_checked(hwnd, ID_REMEMBER_PASSWORD),
        );
        self.set_busy(hwnd, Busy::Idle);
        match result {
            Ok(()) => {
                self.status(hwnd, "游戏已启动");
                self.save_state(hwnd, state);
                unsafe { ShowWindow(hwnd, SW_MINIMIZE) };
            }
            Err(message) => {
                self.status(hwnd, "登录失败");
                message_box(hwnd, &message, MB_ICONERROR);
            }
        }
    }

    fn save_state(&self, hwnd: HWND, state: LauncherState) {
        if *self.state.borrow() == state {
            return;
        }
        match state.save(&self.data_dir) {
            Ok(()) => *self.state.borrow_mut() = state,
            Err(e) => self.status(hwnd, &format!("无法保存 {STATE_FILE}：{e}")),
        }
    }

    fn remember_toggled(&self, hwnd: HWND, id: u16) {
        if is_checked(hwnd, id) {
            if id == ID_REMEMBER_PASSWORD {
                set_checked(hwnd, ID_REMEMBER_USERNAME, true);
                let notice = format!(
                    "密码将以明文保存在客户端目录的 {STATE_FILE} 中。\n\n\
                     请勿在公共电脑上使用，也不要把该文件分享给他人。"
                );
                message_box(hwnd, &notice, MB_ICONINFORMATION);
            }
            return;
        }
        if id == ID_REMEMBER_USERNAME {
            set_checked(hwnd, ID_REMEMBER_PASSWORD, false);
        }
        let saved = self.state.borrow().clone();
        let state = LauncherState::new(
            saved.username.as_deref().unwrap_or(""),
            saved.password.as_deref().unwrap_or(""),
            is_checked(hwnd, ID_REMEMBER_USERNAME) && saved.username.is_some(),
            is_checked(hwnd, ID_REMEMBER_PASSWORD) && saved.password.is_some(),
        );
        self.save_state(hwnd, state);
    }

    fn start_update(&self, hwnd: HWND) {
        let mut job = self.update.borrow_mut();
        if job.running.load(Ordering::Acquire) {
            return self.status(hwnd, "正在停止上一次更新，请稍后再试");
        }
        *job = UpdateJob {
            id: job.id + 1,
            cancel: Arc::default(),
            running: Arc::new(AtomicBool::new(true)),
        };
        let (id, cancel, running) = (job.id, job.cancel.clone(), job.running.clone());
        drop(job);

        self.set_busy(hwnd, Busy::Update);
        self.set_progress(hwnd, Some(0));
        self.status(hwnd, "正在检查更新…");

        let (client, config) = (self.client.clone(), self.config.clone());
        let dir = self.client_dir.clone();
        spawn(hwnd, move |ui| {
            let mut last: Option<(UpdatePhase, Instant)> = None;
            let mut report = |p: UpdateProgress| {
                let due = last.is_none_or(|(phase, at)| {
                    phase != p.phase || p.done == p.total || at.elapsed() > PROGRESS_INTERVAL
                });
                if due {
                    last = Some((p.phase, Instant::now()));
                    ui.post(Event::UpdateProgress(id, p));
                }
            };
            let result = client.hot_update(config.hot_update_enabled, &dir, &cancel, &mut report);
            // The update may replace the executable, which Windows can refuse while it is being
            // read: look at it only now, and before another update may start.
            let game = inspect_game(&config, &dir);
            running.store(false, Ordering::Release);
            ui.post(Event::GameClient(game));
            ui.post(Event::UpdateDone(id, result));
        });
    }

    fn cancel_update(&self, hwnd: HWND) {
        {
            let mut job = self.update.borrow_mut();
            job.cancel.store(true, Ordering::Relaxed);
            job.id += 1;
        }
        self.set_progress(hwnd, None);
        self.set_busy(hwnd, Busy::Idle);
        self.status(hwnd, "已取消更新，再次点击“检查更新”可继续下载");
    }

    fn update_finished(&self, hwnd: HWND, result: Result<Option<usize>, GatewayError>) {
        self.set_progress(hwnd, None);
        self.set_busy(hwnd, Busy::Idle);
        let message = match result {
            Ok(None) => "服务器未开启热更新，可直接登录".into(),
            Ok(Some(0)) => "已是最新版本，请登录".into(),
            Ok(Some(count)) => format!("更新完成，共更新 {count} 个文件，请登录"),
            Err(e) => format!("更新失败：{e}。可点击“检查更新”重试"),
        };
        self.status(hwnd, &message);
    }

    fn account_dialog(&self, hwnd: HWND, mode: AccountMode) {
        let dialog = AccountDialog {
            mode,
            client: self.client.clone(),
            busy: Cell::new(false),
            completed: RefCell::new(None),
        };
        let username = text(hwnd, ID_USERNAME);
        dialog.show(self.ui, hwnd, &username);

        if let Some(username) = dialog.completed.take() {
            set_text(hwnd, ID_USERNAME, &username);
            set_text(hwnd, ID_PASSWORD, "");
            let saved = self.state.borrow().clone();
            if saved.username.as_deref() == Some(&username) && saved.password.is_some() {
                self.save_state(
                    hwnd,
                    LauncherState {
                        password: None,
                        ..saved
                    },
                );
            }
            focus(hwnd, ID_PASSWORD);
        }
    }

    fn cdk_dialog(&self, hwnd: HWND) {
        let dialog = CdkDialog {
            client: self.client.clone(),
            busy: Cell::new(CdkBusy::Idle),
        };
        dialog.show(
            self.ui,
            hwnd,
            text(hwnd, ID_USERNAME).trim(),
            &text(hwnd, ID_PASSWORD),
        );
    }

    fn assist_dialog(&self, hwnd: HWND) {
        match AssistConfig::load(&self.data_dir) {
            Ok(config) => {
                let dialog = AssistDialog {
                    dir: self.data_dir.clone(),
                    config: RefCell::new(config),
                };
                dialog.show(self.ui, hwnd);
            }
            Err(e) => {
                message_box(hwnd, &format!("无法读取 {ASSIST_FILE}：{e}"), MB_ICONERROR);
            }
        }
    }
}

fn inspect_game(config: &LauncherConfig, dir: &Path) -> Option<Compatibility> {
    let executable = launch::find_game(config, dir).ok()?;
    Compatibility::of_file(&executable).ok()
}

const PROGRESS_INTERVAL: Duration = Duration::from_millis(100);

impl Window for MainWindow<'_> {
    fn command(&self, hwnd: HWND, id: u16, code: u32) {
        if code != BN_CLICKED {
            return;
        }
        match (self.busy.get(), id) {
            (Busy::Update, ID_UPDATE) => self.cancel_update(hwnd),
            (Busy::Idle, ID_OK) => self.login(hwnd),
            (Busy::Idle, ID_UPDATE) => self.start_update(hwnd),
            (Busy::Idle, ID_REGISTER) => self.account_dialog(hwnd, AccountMode::Register),
            (Busy::Idle, ID_CHANGE_PASSWORD) => {
                self.account_dialog(hwnd, AccountMode::ChangePassword)
            }
            (Busy::Idle, ID_CDK) => self.cdk_dialog(hwnd),
            (Busy::Idle, ID_ASSIST) => self.assist_dialog(hwnd),
            (Busy::Idle, ID_REMEMBER_USERNAME | ID_REMEMBER_PASSWORD) => {
                self.remember_toggled(hwnd, id)
            }
            _ => {}
        }
    }

    fn event(&self, hwnd: HWND, event: Event) {
        match event {
            Event::Config(Ok(config)) => {
                if !config.server_name.is_empty() {
                    set_text(hwnd, ID_SERVER_NAME, &config.server_name);
                }
                let channels = config.channel_names().join("、");
                if !channels.is_empty() {
                    set_text(hwnd, ID_CHANNELS, &format!("线路：{channels}"));
                }
                let announcement = match config.announcement.trim() {
                    "" => "暂无公告".into(),
                    text => text.replace("\r\n", "\n").replace('\n', "\r\n"),
                };
                set_text(hwnd, ID_ANNOUNCEMENT, &announcement);
                self.arrange_actions(hwnd, config.cdk_enabled);
            }
            Event::Config(Err(e)) => {
                set_text(hwnd, ID_ANNOUNCEMENT, &format!("公告获取失败：{e}"));
            }
            Event::GameClient(compatibility) => {
                let notice = compatibility.map_or("", Compatibility::describe);
                set_text(hwnd, ID_GAME_CLIENT, notice);
            }
            Event::Login(result) => self.login_finished(hwnd, result),
            Event::UpdateProgress(id, p) if id == self.update.borrow().id => {
                let action = match p.phase {
                    UpdatePhase::Checking => "正在校验",
                    UpdatePhase::Downloading => "正在下载",
                };
                let mib = |bytes| bytes as f64 / (1024.0 * 1024.0);
                self.set_progress(hwnd, Some(p.done.saturating_mul(1000) / p.total.max(1)));
                let (done, total) = (mib(p.done), mib(p.total));
                self.status(
                    hwnd,
                    &format!("{action} {}（{done:.1}/{total:.1} MB）", p.file),
                );
            }
            Event::UpdateDone(id, result) if id == self.update.borrow().id => {
                self.update_finished(hwnd, result)
            }
            _ => {}
        }
    }

    fn closing(&self, _hwnd: HWND) {
        self.update.borrow().cancel.store(true, Ordering::Relaxed);
    }
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum AccountMode {
    Register,
    ChangePassword,
}

const ID_ACCOUNT: u16 = 200;
const ID_OLD_PASSWORD: u16 = 201;
const ID_NEW_PASSWORD: u16 = 202;
const ID_CONFIRM: u16 = 203;
const ID_QQ: u16 = 204;

struct AccountDialog {
    mode: AccountMode,
    client: GatewayClient,
    busy: Cell<bool>,
    completed: RefCell<Option<String>>,
}

impl AccountDialog {
    fn show(&self, ui: &Ui, owner: HWND, username: &str) {
        let password = ES_PASSWORD as u32;
        let (title, submit, rows) = match self.mode {
            AccountMode::Register => (
                "注册账号",
                "注册",
                [
                    (ID_ACCOUNT, "账号", 0),
                    (ID_NEW_PASSWORD, "密码", password),
                    (ID_CONFIRM, "确认密码", password),
                    (ID_QQ, "QQ（选填）", ES_NUMBER as u32),
                ],
            ),
            AccountMode::ChangePassword => (
                "修改密码",
                "确认修改",
                [
                    (ID_ACCOUNT, "账号", 0),
                    (ID_OLD_PASSWORD, "原密码", password),
                    (ID_NEW_PASSWORD, "新密码", password),
                    (ID_CONFIRM, "确认新密码", password),
                ],
            ),
        };
        ui.run_modal(owner, title, (340, 216), self, |b| {
            for (i, (id, label, style)) in (0..).zip(rows) {
                let y = 20 + i * 36;
                b.label(ID_NONE, label, (20, y + 4, 84, 20));
                b.edit(id, style, (108, y, 212, 26));
            }
            b.button(ID_OK, submit, (108, 172, 102, 28));
            b.button(ID_CANCEL, "取消", (218, 172, 102, 28));

            let known = self.mode == AccountMode::ChangePassword && !username.is_empty();
            if known {
                set_text(b.parent, ID_ACCOUNT, username);
            }
            focus(b.parent, if known { ID_OLD_PASSWORD } else { ID_ACCOUNT });
        });
    }

    fn submit(&self, hwnd: HWND) {
        let username = text(hwnd, ID_ACCOUNT).trim().to_owned();
        let old = text(hwnd, ID_OLD_PASSWORD);
        let new = text(hwnd, ID_NEW_PASSWORD);
        let qq = text(hwnd, ID_QQ);

        let problem = if username.is_empty() {
            Some((ID_ACCOUNT, "请输入账号。"))
        } else if self.mode == AccountMode::ChangePassword && old.is_empty() {
            Some((ID_OLD_PASSWORD, "请输入原密码。"))
        } else if new.is_empty() {
            Some((ID_NEW_PASSWORD, "请输入密码。"))
        } else if new != text(hwnd, ID_CONFIRM) {
            Some((ID_CONFIRM, "两次输入的密码不一致。"))
        } else {
            None
        };
        if let Some((field, message)) = problem {
            message_box(hwnd, message, MB_ICONWARNING);
            return focus(hwnd, field);
        }

        self.set_busy(hwnd, true);
        let (client, mode) = (self.client.clone(), self.mode);
        spawn(hwnd, move |ui| {
            ui.post(Event::Account(match mode {
                AccountMode::Register => client.register(&username, &new, &qq),
                AccountMode::ChangePassword => client.change_password(&username, &old, &new),
            }));
        });
    }

    fn set_busy(&self, hwnd: HWND, busy: bool) {
        self.busy.set(busy);
        for id in [
            ID_ACCOUNT,
            ID_OLD_PASSWORD,
            ID_NEW_PASSWORD,
            ID_CONFIRM,
            ID_QQ,
            ID_OK,
        ] {
            enable(hwnd, id, !busy);
        }
    }
}

impl Window for AccountDialog {
    fn command(&self, hwnd: HWND, id: u16, code: u32) {
        match id {
            ID_OK if code == BN_CLICKED && !self.busy.get() => self.submit(hwnd),
            ID_CANCEL => close(hwnd),
            _ => {}
        }
    }

    fn event(&self, hwnd: HWND, event: Event) {
        let Event::Account(result) = event else {
            return;
        };
        self.set_busy(hwnd, false);
        match result {
            Ok(()) => {
                *self.completed.borrow_mut() = Some(text(hwnd, ID_ACCOUNT).trim().to_owned());
                let message = match self.mode {
                    AccountMode::Register => "注册成功，请登录。",
                    AccountMode::ChangePassword => "密码修改成功，请使用新密码登录。",
                };
                message_box(hwnd, message, MB_ICONINFORMATION);
                close(hwnd);
            }
            Err(e) => {
                message_box(hwnd, &e.to_string(), MB_ICONERROR);
                focus(hwnd, ID_ACCOUNT);
            }
        }
    }
}

const ID_CDK_USERNAME: u16 = 400;
const ID_CDK_PASSWORD: u16 = 401;
const ID_CDK_CHARACTER: u16 = 402;
const ID_CDK_QUERY: u16 = 403;
const ID_CDK_CODE: u16 = 404;
const NO_CHARACTER: u32 = 0;

#[derive(Clone, Copy, PartialEq, Eq)]
enum CdkBusy {
    Idle,
    Query,
    Redeem,
}

struct CdkDialog {
    client: GatewayClient,
    busy: Cell<CdkBusy>,
}

impl CdkDialog {
    fn show(&self, ui: &Ui, owner: HWND, username: &str, password: &str) {
        ui.run_modal(owner, "CDK 兑换", (380, 220), self, |b| {
            b.label(ID_NONE, "账号", (20, 24, 56, 20));
            b.edit(ID_CDK_USERNAME, 0, (80, 20, 280, 26));
            b.label(ID_NONE, "密码", (20, 60, 56, 20));
            b.edit(ID_CDK_PASSWORD, ES_PASSWORD as u32, (80, 56, 280, 26));
            b.label(ID_NONE, "角色", (20, 96, 56, 20));
            let style = WS_TABSTOP | WS_VSCROLL | CBS_DROPDOWNLIST as u32;
            let bounds = (80, 92, 188, COMBO_HEIGHT_WITH_LIST);
            b.control("COMBOBOX", "", style, 0, ID_CDK_CHARACTER, bounds);
            b.button(ID_CDK_QUERY, "查询角色", (276, 91, 84, 28));
            b.label(ID_NONE, "兑换码", (20, 132, 56, 20));
            b.edit(ID_CDK_CODE, 0, (80, 128, 280, 26));
            b.button(ID_OK, "立即兑换", (146, 176, 102, 28));
            b.button(ID_CANCEL, "关闭", (258, 176, 102, 28));

            set_text(b.parent, ID_CDK_USERNAME, username);
            set_text(b.parent, ID_CDK_PASSWORD, password);
            self.fill(b.parent, None);
            focus(
                b.parent,
                if username.is_empty() {
                    ID_CDK_USERNAME
                } else if password.is_empty() {
                    ID_CDK_PASSWORD
                } else {
                    ID_CDK_QUERY
                },
            );
        });
    }

    fn fill(&self, hwnd: HWND, characters: Option<&[PlayerCharacter]>) {
        let combo = item(hwnd, ID_CDK_CHARACTER);
        send(combo, CB_RESETCONTENT, 0, 0);
        let add = |label: &str, charac_no: u32| {
            let label = wide(label);
            let index = send(combo, CB_ADDSTRING, 0, label.as_ptr() as LPARAM);
            send(
                combo,
                CB_SETITEMDATA,
                index as WPARAM,
                charac_no as usize as LPARAM,
            );
        };
        if let Some(characters) = characters {
            for character in characters {
                add(&character.label(), character.charac_no);
            }
            add("不选择角色（仅限点券类奖励）", NO_CHARACTER);
            send(combo, CB_SETCURSEL, 0, 0);
        }
    }

    fn credentials(&self, hwnd: HWND) -> Option<(String, String)> {
        let username = text(hwnd, ID_CDK_USERNAME).trim().to_owned();
        let password = text(hwnd, ID_CDK_PASSWORD);
        if username.is_empty() || password.is_empty() {
            message_box(hwnd, "请输入账号和密码。", MB_ICONWARNING);
            focus(
                hwnd,
                if username.is_empty() {
                    ID_CDK_USERNAME
                } else {
                    ID_CDK_PASSWORD
                },
            );
            return None;
        }
        Some((username, password))
    }

    fn query(&self, hwnd: HWND) {
        let Some((username, password)) = self.credentials(hwnd) else {
            return;
        };
        self.set_busy(hwnd, CdkBusy::Query);
        let client = self.client.clone();
        spawn(hwnd, move |ui| {
            ui.post(Event::Characters(client.characters(&username, &password)));
        });
    }

    fn redeem(&self, hwnd: HWND) {
        let Some((username, password)) = self.credentials(hwnd) else {
            return;
        };
        let combo = item(hwnd, ID_CDK_CHARACTER);
        let index = send(combo, CB_GETCURSEL, 0, 0);
        if index < 0 {
            message_box(hwnd, "请先点击“查询角色”，再选择收货角色。", MB_ICONWARNING);
            return focus(hwnd, ID_CDK_QUERY);
        }
        let charac_no = send(combo, CB_GETITEMDATA, index as WPARAM, 0) as u32;
        let charac_no = (charac_no != NO_CHARACTER).then_some(charac_no);
        let code = text(hwnd, ID_CDK_CODE).trim().to_owned();
        set_text(hwnd, ID_CDK_CODE, &code);
        if code.is_empty() {
            message_box(hwnd, "请输入兑换码。", MB_ICONWARNING);
            return focus(hwnd, ID_CDK_CODE);
        }

        self.set_busy(hwnd, CdkBusy::Redeem);
        let client = self.client.clone();
        spawn(hwnd, move |ui| {
            let result = client.redeem_cdk(&username, &password, charac_no, &code);
            ui.post(Event::Redeem(result));
        });
    }

    fn set_busy(&self, hwnd: HWND, busy: CdkBusy) {
        self.busy.set(busy);
        for id in [
            ID_CDK_USERNAME,
            ID_CDK_PASSWORD,
            ID_CDK_CHARACTER,
            ID_CDK_QUERY,
            ID_CDK_CODE,
            ID_OK,
        ] {
            enable(hwnd, id, busy == CdkBusy::Idle);
        }
        enable(hwnd, ID_CANCEL, busy != CdkBusy::Redeem);
        let label = |on, busy, idle| if on { busy } else { idle };
        set_text(
            hwnd,
            ID_CDK_QUERY,
            label(busy == CdkBusy::Query, "查询中…", "查询角色"),
        );
        set_text(
            hwnd,
            ID_OK,
            label(busy == CdkBusy::Redeem, "兑换中…", "立即兑换"),
        );
    }
}

impl Window for CdkDialog {
    fn command(&self, hwnd: HWND, id: u16, code: u32) {
        let idle = self.busy.get() == CdkBusy::Idle;
        match id {
            ID_OK if code == BN_CLICKED && idle => self.redeem(hwnd),
            ID_CDK_QUERY if code == BN_CLICKED && idle => self.query(hwnd),
            ID_CDK_USERNAME if code == EN_CHANGE => self.fill(hwnd, None),
            ID_CANCEL => close(hwnd),
            _ => {}
        }
    }

    fn may_close(&self) -> bool {
        self.busy.get() != CdkBusy::Redeem
    }

    fn event(&self, hwnd: HWND, event: Event) {
        match event {
            Event::Characters(result) => {
                self.set_busy(hwnd, CdkBusy::Idle);
                match result {
                    Ok(characters) => {
                        self.fill(hwnd, Some(&characters));
                        if characters.is_empty() {
                            let notice = "该账号还没有角色，目前只能兑换点券类奖励。";
                            message_box(hwnd, notice, MB_ICONINFORMATION);
                        }
                        focus(hwnd, ID_CDK_CODE);
                    }
                    Err(e) => {
                        self.fill(hwnd, None);
                        message_box(hwnd, &e.to_string(), MB_ICONERROR);
                        focus(hwnd, ID_CDK_PASSWORD);
                    }
                }
            }
            Event::Redeem(result) => {
                self.set_busy(hwnd, CdkBusy::Idle);
                match result {
                    Ok(reward) => {
                        set_text(hwnd, ID_CDK_CODE, "");
                        message_box(hwnd, &reward.message(), MB_ICONINFORMATION);
                    }
                    Err(e) => message_box(hwnd, &e.to_string(), MB_ICONERROR),
                }
                focus(hwnd, ID_CDK_CODE);
            }
            _ => {}
        }
    }
}

const ID_SWITCH_BASE: u16 = 300;
const ID_HOTKEY_BASE: u16 = 320;
const ID_DEFAULTS: u16 = 340;

struct AssistDialog {
    dir: PathBuf,
    config: RefCell<AssistConfig>,
}

impl AssistDialog {
    fn show(&self, ui: &Ui, owner: HWND) {
        ui.run_modal(owner, "内辅设置", (440, 400), self, |b| {
            b.label(ID_NONE, "功能开关", (20, 14, 400, 20));
            for (i, switch) in (0..).zip(Switch::ALL) {
                let bounds = (20 + i % 2 * 204, 38 + i / 2 * 26, 196, 22);
                b.checkbox(ID_SWITCH_BASE + i as u16, switch.label(), bounds);
            }

            b.label(ID_NONE, "热键", (20, 204, 400, 20));
            for (i, hotkey) in (0..).zip(Hotkey::ALL) {
                let (x, y) = (20 + i % 2 * 204, 230 + i / 2 * 34);
                b.label(ID_NONE, hotkey.label(), (x, y + 4, 84, 20));
                let style = WS_TABSTOP | WS_VSCROLL | CBS_DROPDOWNLIST as u32;
                let id = ID_HOTKEY_BASE + i as u16;
                b.control(
                    "COMBOBOX",
                    "",
                    style,
                    0,
                    id,
                    (x + 88, y, 104, COMBO_HEIGHT_WITH_LIST),
                );
            }

            b.button(ID_DEFAULTS, "恢复默认", (20, 352, 96, 28));
            b.button(ID_OK, "保存", (216, 352, 98, 28));
            b.button(ID_CANCEL, "取消", (322, 352, 98, 28));
            self.fill(b.parent, &self.config.borrow());
            focus(b.parent, ID_SWITCH_BASE);
        });
    }

    fn fill(&self, hwnd: HWND, config: &AssistConfig) {
        for (id, switch) in (ID_SWITCH_BASE..).zip(Switch::ALL) {
            set_checked(hwnd, id, config.is_on(switch));
        }
        for (id, hotkey) in (ID_HOTKEY_BASE..).zip(Hotkey::ALL) {
            let current = config.hotkey(hotkey);
            let mut keys = selectable_keys();
            if !keys.contains(&current) {
                keys.push(current);
            }
            let combo = item(hwnd, id);
            send(combo, CB_RESETCONTENT, 0, 0);
            for key in keys {
                let name = wide(key_name(key));
                let index = send(combo, CB_ADDSTRING, 0, name.as_ptr() as LPARAM);
                send(combo, CB_SETITEMDATA, index as WPARAM, key.into());
                if key == current {
                    send(combo, CB_SETCURSEL, index as WPARAM, 0);
                }
            }
        }
    }

    fn save(&self, hwnd: HWND) {
        let mut config = self.config.borrow().clone();
        for (id, switch) in (ID_SWITCH_BASE..).zip(Switch::ALL) {
            config.set(switch, is_checked(hwnd, id));
        }
        for (id, hotkey) in (ID_HOTKEY_BASE..).zip(Hotkey::ALL) {
            let combo = item(hwnd, id);
            let index = send(combo, CB_GETCURSEL, 0, 0);
            if let Ok(vk) = u8::try_from(send(combo, CB_GETITEMDATA, index as WPARAM, 0)) {
                config.set_hotkey(hotkey, vk);
            }
        }

        if let Some((a, b)) = config.hotkey_conflict() {
            let message = format!("“{}”和“{}”使用了相同的热键。", a.label(), b.label());
            return message_box(hwnd, &message, MB_ICONWARNING);
        }
        match config.save(&self.dir) {
            Ok(()) => close(hwnd),
            Err(e) => message_box(hwnd, &format!("无法保存 {ASSIST_FILE}：{e}"), MB_ICONERROR),
        }
    }
}

impl Window for AssistDialog {
    fn command(&self, hwnd: HWND, id: u16, code: u32) {
        match id {
            ID_OK if code == BN_CLICKED => self.save(hwnd),
            ID_CANCEL => close(hwnd),
            ID_DEFAULTS if code == BN_CLICKED => self.fill(hwnd, &AssistConfig::default()),
            _ => {}
        }
    }

    fn event(&self, _hwnd: HWND, _event: Event) {}
}
