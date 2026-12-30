use std::cell::{Cell, RefCell};
use std::ffi::c_void;
use std::mem::{size_of, zeroed};
use std::path::{Path, PathBuf};
use std::process::ExitCode;
use std::ptr::{null, null_mut};
use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::Arc;
use std::time::{Duration, Instant};

use windows_sys::Win32::Foundation::{HWND, LPARAM, LRESULT, POINT, RECT, WPARAM};
use windows_sys::Win32::Graphics::Gdi::*;
use windows_sys::Win32::System::LibraryLoader::GetModuleHandleW;
use windows_sys::Win32::System::SystemServices::SS_OWNERDRAW;
use windows_sys::Win32::UI::Controls::*;
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{
    EnableWindow, GetCapture, GetFocus, IsWindowEnabled, ReleaseCapture, SetCapture, SetFocus,
    VK_ESCAPE,
};
use windows_sys::Win32::UI::Shell::{DefSubclassProc, SetWindowSubclass};
use windows_sys::Win32::UI::WindowsAndMessaging::*;

use crate::assist_ini::{key_name, selectable_keys, AssistConfig, Hotkey, Switch, ASSIST_FILE};
use crate::background;
use crate::config::{data_dir, LauncherConfig, LauncherState, STATE_FILE};
use crate::game_client::Compatibility;
use crate::gateway::{
    BaseUrl, GatewayClient, GatewayConfig, GatewayError, PlayerCharacter, RedeemResult,
    UpdatePhase, UpdateProgress,
};
use crate::launch;
use crate::skin::{self, Look, Skin};
use crate::wide::wide;
use crate::winhttp::WinHttpTransport;

const APP_TITLE: &str = "AradGate 登录器";
const WM_APP_EVENT: u32 = WM_APP + 1;

// IsDialogMessageW maps Enter to IDOK and Esc to IDCANCEL.
const ID_OK: u16 = IDOK as u16;
const ID_CANCEL: u16 = IDCANCEL as u16;

// Shared by all windows.
const ID_MINIMIZE: u16 = 0xFFFE;
const ID_CLOSE: u16 = 0xFFFD;
const ID_MESSAGE: u16 = 0xFFFC;

const SS_NOPREFIX: u32 = 0x80;

pub fn run(client_dir: PathBuf) -> ExitCode {
    let fail = |message: &str| {
        fatal(message);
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
        frame: Frame::new(&ui),
        state: RefCell::new(LauncherState::load(&data_dir)),
        stage: RefCell::new(ui.skin.stage(background::load(&data_dir).as_deref())),
        server_name: RefCell::new(config.server_name.clone()),
        channels: RefCell::default(),
        news: RefCell::new(if config.announcement_enabled {
            News::Hint("正在获取公告…".into())
        } else {
            News::Hidden
        }),
        view: Cell::new(View::Login),
        tone: Cell::new(skin::BRONZE),
        permille: Cell::new(None),
        cdk_enabled: Cell::new(true),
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

struct LoginFailure {
    message: String,
    /// The player has to correct the account or password.
    rejected: bool,
}

enum Event {
    Config(Result<GatewayConfig, GatewayError>),
    Background(background::Change),
    GameClient(Option<Compatibility>),
    Login(Result<(), LoginFailure>),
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

/// The state every window needs for its own title bar and focus handling.
struct Frame<'a> {
    ui: &'a Ui,
    focus: Cell<HWND>,
    system_border: Cell<bool>,
}

impl<'a> Frame<'a> {
    fn new(ui: &'a Ui) -> Self {
        Self {
            ui,
            focus: Cell::new(null_mut()),
            system_border: Cell::new(false),
        }
    }
}

// Win32 re-enters the window procedure freely: methods take `&self` and must keep
// `RefCell` borrows short.
trait Window {
    fn frame(&self) -> &Frame<'_>;
    fn paint(&self, hwnd: HWND, hdc: HDC);
    fn command(&self, hwnd: HWND, id: u16, code: u32);
    fn event(&self, hwnd: HWND, event: Event);
    /// Whether the window can be dragged at this point, in device-independent pixels.
    fn is_title_bar(&self, _x: i32, y: i32) -> bool {
        y < TITLE_BAR
    }
    fn mouse(&self, _hwnd: HWND, _msg: u32, _x: i32, _y: i32) {}
    fn closing(&self, _hwnd: HWND) {}
    fn may_close(&self) -> bool {
        true
    }
}

struct Ui {
    skin: Skin,
}

const CLASS_NAME: &str = "AradGateLauncherWindow";
const TITLE_BAR: i32 = 40;

impl Ui {
    fn init() -> Self {
        unsafe {
            let controls = INITCOMMONCONTROLSEX {
                dwSize: size_of::<INITCOMMONCONTROLSEX>() as u32,
                dwICC: ICC_STANDARD_CLASSES,
            };
            InitCommonControlsEx(&controls);

            let instance = GetModuleHandleW(null());
            let icon = |metric| {
                let size = GetSystemMetrics(metric);
                let id = 1 as *const u16; // the only icon in launcher.rc
                LoadImageW(instance, id, IMAGE_ICON, size, size, LR_SHARED) as HICON
            };
            let class_name = wide(CLASS_NAME);
            let class = WNDCLASSEXW {
                cbSize: size_of::<WNDCLASSEXW>() as u32,
                style: CS_DROPSHADOW,
                lpfnWndProc: Some(window_proc),
                hInstance: instance,
                hIcon: icon(SM_CXICON),
                hIconSm: icon(SM_CXSMICON),
                hCursor: LoadCursorW(null_mut(), IDC_ARROW),
                lpszClassName: class_name.as_ptr(),
                ..zeroed()
            };
            RegisterClassExW(&class);
        }
        Self { skin: Skin::init() }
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
        let mut style = WS_POPUP | WS_SYSMENU | WS_CLIPCHILDREN;
        let mut ex_style = 0;
        if owner.is_null() {
            style |= WS_MINIMIZEBOX;
            ex_style = WS_EX_APPWINDOW;
        }
        let (width, height) = (self.skin.scale(size.0), self.skin.scale(size.1));

        let mut area: RECT = zeroed();
        if owner.is_null() || GetWindowRect(owner, &mut area) == 0 {
            SystemParametersInfoW(SPI_GETWORKAREA, 0, (&mut area as *mut RECT).cast(), 0);
        }
        let hwnd = CreateWindowExW(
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
        );
        if !hwnd.is_null() {
            let system_border = self.skin.frame_window(hwnd);
            (*window).frame().system_border.set(system_border);
        }
        hwnd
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
            let builder = Builder {
                skin: &self.skin,
                parent: hwnd,
            };
            build(&builder);
            builder.title_button(ID_CLOSE, Look::Close, "关闭", size.0 - 44);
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

    /// Shows a result in the message area of a window. One that does not fit there is cut off
    /// and also shown in full in a window of its own.
    fn show_message(&self, hwnd: HWND, look: Look, message: &str) {
        let area = item(hwnd, ID_MESSAGE);
        look.apply(area);
        set_text(hwnd, ID_MESSAGE, message);
        unsafe {
            ShowWindow(
                area,
                if message.is_empty() {
                    SW_HIDE
                } else {
                    SW_SHOWNA
                },
            );
            InvalidateRect(area, null(), 0);
        }
        if !message.is_empty() && !self.skin.message_fits(area, look, message) {
            self.notice(hwnd, message);
        }
    }

    fn notice(&self, owner: HWND, message: &str) {
        const WIDTH: i32 = 420;
        let inner = WIDTH - 2 * DIALOG_MARGIN;
        let height = skin::with_dc(owner, |hdc| {
            let width = self.skin.scale(inner);
            self.skin.text_height(hdc, self.skin.small, message, width)
        });
        let height = (self.skin.unscale(height) + 2).clamp(20, 400);
        let dialog = Notice {
            frame: Frame::new(self),
        };
        self.run_modal(owner, "提示", (WIDTH, height + 118), &dialog, |b| {
            b.message((DIALOG_MARGIN, 52, inner, height));
            set_text(b.parent, ID_MESSAGE, message);
            let bounds = (WIDTH - DIALOG_MARGIN - 88, height + 68, 88, 32);
            b.button(ID_OK, "知道了", Look::GoldSmall, bounds);
            focus(b.parent, ID_OK);
        });
    }

    fn paint_dialog(&self, hwnd: HWND, hdc: HDC) {
        let mut area = self.skin.rect((DIALOG_MARGIN, 12, 300, 24));
        let flags = DT_SINGLELINE | DT_VCENTER | DT_NOPREFIX;
        let title = skin::window_text(hwnd);
        skin::draw_text(
            hdc,
            self.skin.titles[2],
            skin::TEXT,
            &mut area,
            &title,
            flags,
        );
    }
}

const DIALOG_MARGIN: i32 = 22;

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
    let frame = window.frame();
    let skin = &frame.ui.skin;
    let position = || (lparam as i16 as i32, (lparam >> 16) as i16 as i32);

    match msg {
        WM_COMMAND => {
            let (id, code) = ((wparam & 0xFFFF) as u16, (wparam >> 16) as u32 & 0xFFFF);
            match id {
                ID_CLOSE => close(hwnd),
                ID_MINIMIZE => {
                    // The click moved the focus to the button in the title bar.
                    SetFocus(null_mut());
                    ShowWindow(hwnd, SW_MINIMIZE);
                }
                _ => {
                    let control = lparam as HWND;
                    if code == EN_CHANGE && Look::of(control) == Look::FieldBad {
                        Look::Field.apply(control);
                    }
                    if matches!(code, EN_CHANGE | EN_SETFOCUS | EN_KILLFOCUS)
                        && Look::of(control) == Look::Field
                    {
                        InvalidateRect(hwnd, &skin.field_frame(hwnd, control), 0);
                    }
                    window.command(hwnd, id, code);
                }
            }
            0
        }
        WM_APP_EVENT => {
            let event = Box::from_raw(lparam as *mut Event);
            window.event(hwnd, *event);
            0
        }
        WM_ERASEBKGND => 1,
        WM_PAINT => {
            let mut paint = zeroed();
            let hdc = BeginPaint(hwnd, &mut paint);
            let area = skin::client_rect(hwnd);
            skin::buffered(hdc, area, |hdc| {
                skin::fill(hdc, area, skin::PANE);
                window.paint(hwnd, hdc);
                skin.paint_fields(hwnd, hdc);
                if !frame.system_border.get() {
                    let (right, bottom) = (area.right, area.bottom);
                    for (left, top, right, bottom) in [
                        (0, 0, right, 1),
                        (0, bottom - 1, right, bottom),
                        (0, 0, 1, bottom),
                        (right - 1, 0, right, bottom),
                    ] {
                        let edge = RECT {
                            left,
                            top,
                            right,
                            bottom,
                        };
                        skin::fill(hdc, edge, skin::FRAME);
                    }
                }
            });
            EndPaint(hwnd, &paint);
            0
        }
        WM_NOTIFY => {
            let header = &*(lparam as *const NMHDR);
            if header.code != NM_CUSTOMDRAW {
                return 0;
            }
            let notification = &*(lparam as *const NMCUSTOMDRAW);
            if notification.dwDrawStage != CDDS_PREPAINT {
                return CDRF_DODEFAULT as LRESULT;
            }
            skin.draw_button(notification)
        }
        WM_DRAWITEM => {
            skin.draw_item(&*(lparam as *const DRAWITEMSTRUCT));
            1
        }
        // Read-only and disabled edits send WM_CTLCOLORSTATIC, not WM_CTLCOLOREDIT.
        WM_CTLCOLORSTATIC | WM_CTLCOLOREDIT | WM_CTLCOLORBTN | WM_CTLCOLORLISTBOX => {
            skin.control_colors(wparam as HDC, lparam as HWND, msg == WM_CTLCOLORLISTBOX)
        }
        WM_SETCURSOR if Look::of(wparam as HWND).is_link() && wparam as HWND != hwnd => {
            SetCursor(LoadCursorW(null_mut(), IDC_HAND));
            1
        }
        WM_NCHITTEST => {
            let (x, y) = position();
            let mut point = POINT { x, y };
            ScreenToClient(hwnd, &mut point);
            if window.is_title_bar(skin.unscale(point.x), skin.unscale(point.y)) {
                HTCAPTION as LRESULT
            } else {
                HTCLIENT as LRESULT
            }
        }
        WM_LBUTTONDOWN | WM_MOUSEMOVE | WM_LBUTTONUP => {
            let (x, y) = position();
            if msg == WM_LBUTTONDOWN {
                // The edits are smaller than the frames drawn around them.
                let edit = skin::children(hwnd).find(|&child| {
                    matches!(Look::of(child), Look::Field | Look::FieldBad)
                        && IsWindowVisible(child) != 0
                        && IsWindowEnabled(child) != 0
                        && skin::contains(skin.field_frame(hwnd, child), x, y)
                });
                if let Some(edit) = edit {
                    SetFocus(edit);
                    return 0;
                }
            }
            window.mouse(hwnd, msg, x, y);
            0
        }
        WM_ACTIVATE => {
            if (wparam & 0xFFFF) as u32 == WA_INACTIVE {
                frame.focus.set(GetFocus());
                return 0;
            }
            DefWindowProcW(hwnd, msg, wparam, lparam)
        }
        // Windows focuses the window itself when it is activated again.
        WM_SETFOCUS => {
            let control = frame.focus.get();
            if IsChild(hwnd, control) != 0 && IsWindowEnabled(control) != 0 {
                SetFocus(control);
            }
            0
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

type Bounds = (i32, i32, i32, i32);

const EDIT_MARGINS: WPARAM = (EC_LEFTMARGIN | EC_RIGHTMARGIN) as WPARAM;

struct Builder<'a> {
    skin: &'a Skin,
    parent: HWND,
}

impl Builder<'_> {
    fn control(&self, class: &str, text: &str, style: u32, look: Look, id: u16, b: Bounds) -> HWND {
        let bounds = self.skin.rect(b);
        unsafe {
            let hwnd = CreateWindowExW(
                0,
                wide(class).as_ptr(),
                wide(text).as_ptr(),
                WS_CHILD | WS_VISIBLE | style,
                bounds.left,
                bounds.top,
                bounds.right - bounds.left,
                bounds.bottom - bounds.top,
                self.parent,
                id as usize as HMENU,
                GetModuleHandleW(null()),
                null(),
            );
            look.apply(hwnd);
            SendMessageW(hwnd, WM_SETFONT, self.skin.body as WPARAM, 1);
            hwnd
        }
    }

    fn label(&self, id: u16, text: &str, b: Bounds) {
        let hwnd = self.control("STATIC", text, SS_NOPREFIX, Look::Label, id, b);
        send(hwnd, WM_SETFONT, self.skin.small as WPARAM, 1);
    }

    fn message(&self, b: Bounds) {
        self.control("STATIC", "", SS_OWNERDRAW, Look::Note, ID_MESSAGE, b);
    }

    /// An input whose frame, drawn by the parent, starts at the given position.
    fn field(&self, id: u16, extra: u32, (x, y, width): (i32, i32, i32)) {
        let style = WS_TABSTOP | ES_AUTOHSCROLL as u32 | extra;
        let bounds = (x + 11, y + 8, width - 22, 20);
        let hwnd = self.control("EDIT", "", style, Look::Field, id, bounds);
        send(hwnd, EM_SETLIMITTEXT, 64, 0);
        send(hwnd, EM_SETMARGINS, EDIT_MARGINS, 0);
    }

    fn checkbox(&self, id: u16, text: &str, b: Bounds) {
        let style = WS_TABSTOP | BS_AUTOCHECKBOX as u32;
        self.control("BUTTON", text, style, Look::Check, id, b);
    }

    fn button(&self, id: u16, text: &str, look: Look, b: Bounds) {
        let kind = if id == ID_OK {
            BS_DEFPUSHBUTTON
        } else {
            BS_PUSHBUTTON
        };
        self.control("BUTTON", text, WS_TABSTOP | kind as u32, look, id, b);
    }

    fn title_button(&self, id: u16, look: Look, text: &str, x: i32) {
        // The outermost pixel belongs to the window border.
        let bounds = (x - 1, 1, 44, 33);
        self.control("BUTTON", text, BS_PUSHBUTTON as u32, look, id, bounds);
    }

    fn combo(&self, id: u16, (x, y, width, height): Bounds) {
        const LIST_HEIGHT: i32 = 260;
        let style = WS_TABSTOP
            | WS_VSCROLL
            | (CBS_DROPDOWNLIST | CBS_OWNERDRAWFIXED | CBS_HASSTRINGS) as u32;
        let bounds = (x, y, width, LIST_HEIGHT);
        let hwnd = self.control("COMBOBOX", "", style, Look::Combo, id, bounds);
        let height = self.skin.scale(height);
        send(hwnd, CB_SETITEMHEIGHT, 0, self.skin.scale(28) as LPARAM);
        send(hwnd, CB_SETITEMHEIGHT, WPARAM::MAX, height as LPARAM);
        // Windows adds a border of its own to the height it is given.
        let border = skin::client_rect(hwnd).bottom - height;
        send(
            hwnd,
            CB_SETITEMHEIGHT,
            WPARAM::MAX,
            (height - border) as LPARAM,
        );
        unsafe {
            let skin = self.skin as *const Skin as usize;
            SetWindowSubclass(hwnd, Some(skin::combo_proc), 1, skin);
            let mut info = COMBOBOXINFO {
                cbSize: size_of::<COMBOBOXINFO>() as u32,
                ..zeroed()
            };
            if GetComboBoxInfo(hwnd, &mut info) != 0 {
                // Dark scroll bar; systems without this theme keep the regular one.
                SetWindowTheme(info.hwndList, wide("DarkMode_Explorer").as_ptr(), null());
            }
        }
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
    skin::window_text(item(hwnd, id))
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

fn show(hwnd: HWND, id: u16, on: bool) {
    unsafe { ShowWindow(item(hwnd, id), if on { SW_SHOWNA } else { SW_HIDE }) };
}

fn place(skin: &Skin, hwnd: HWND, id: u16, bounds: Bounds) {
    let r = skin.rect(bounds);
    let (width, height) = (r.right - r.left, r.bottom - r.top);
    unsafe { MoveWindow(item(hwnd, id), r.left, r.top, width, height, 1) };
}

fn redraw(hwnd: HWND) {
    let flags = RDW_INVALIDATE | RDW_ALLCHILDREN;
    unsafe { RedrawWindow(hwnd, null(), null_mut(), flags) };
}

fn focus(hwnd: HWND, id: u16) {
    let control = item(hwnd, id);
    if matches!(Look::of(control), Look::Field | Look::FieldBad) {
        send(control, EM_SETSEL, 0, -1);
    }
    unsafe { SetFocus(control) };
}

/// Points out the input that has to be corrected.
fn reject(hwnd: HWND, id: u16) {
    Look::FieldBad.apply(item(hwnd, id));
    focus(hwnd, id);
    unsafe { InvalidateRect(hwnd, null(), 0) };
}

fn close(hwnd: HWND) {
    unsafe { PostMessageW(hwnd, WM_CLOSE, 0, 0) };
}

/// For problems that keep the main window from opening.
fn fatal(message: &str) {
    let (message, title) = (wide(message), wide(APP_TITLE));
    unsafe {
        MessageBoxW(
            null_mut(),
            message.as_ptr(),
            title.as_ptr(),
            MB_OK | MB_ICONERROR,
        )
    };
}

struct Notice<'a> {
    frame: Frame<'a>,
}

impl Window for Notice<'_> {
    fn frame(&self) -> &Frame<'_> {
        &self.frame
    }

    fn paint(&self, hwnd: HWND, hdc: HDC) {
        self.frame.ui.paint_dialog(hwnd, hdc);
    }

    fn command(&self, hwnd: HWND, id: u16, _code: u32) {
        if matches!(id, ID_OK | ID_CANCEL) {
            close(hwnd);
        }
    }

    fn event(&self, _hwnd: HWND, _event: Event) {}
}

const ID_ANNOUNCEMENT: u16 = 102;
const ID_USERNAME: u16 = 103;
const ID_PASSWORD: u16 = 104;
const ID_REMEMBER_USERNAME: u16 = 105;
const ID_REMEMBER_PASSWORD: u16 = 106;
const ID_REGISTER: u16 = 107;
const ID_CHANGE_PASSWORD: u16 = 108;
const ID_ASSIST: u16 = 109;
const ID_UPDATE: u16 = 110;
const ID_STATUS: u16 = 112;
const ID_CDK: u16 = 113;
const ID_CANCEL_UPDATE: u16 = 114;
const ID_BACK: u16 = 115;
const ID_USERNAME_LABEL: u16 = 116;
const ID_PASSWORD_LABEL: u16 = 117;
const ID_GAME_CLIENT: u16 = 118;

const ID_ACCOUNT: u16 = 200;
const ID_OLD_PASSWORD: u16 = 201;
const ID_NEW_PASSWORD: u16 = 202;
const ID_CONFIRM: u16 = 203;
const ID_QQ: u16 = 204;
/// Added to the ID of an input to get the ID of its label.
const LABEL: u16 = 10;

const WIDTH: i32 = 860;
const RAIL_TOP: i32 = skin::STAGE.1;
const HEIGHT: i32 = RAIL_TOP + 36;
const PANE_LEFT: i32 = skin::STAGE.0 + 28;
const PANE_WIDTH: i32 = WIDTH - 28 - PANE_LEFT;
const TOOLS_TOP: i32 = 434;
const NEWS: Bounds = (20, 346, 472, 122);
const STATUS: Bounds = (36, RAIL_TOP + 6, 400, 24);
/// While updating, the status also takes the place of the note about the game client.
const STATUS_UPDATING: Bounds = (36, RAIL_TOP + 6, 620, 24);
const GAME_CLIENT: Bounds = (448, RAIL_TOP + 6, WIDTH - 20 - 448, 24);

const PLAINTEXT_NOTE: &str = "密码以明文保存在本机，请勿在公共电脑使用，也不要分享客户端目录。";

#[derive(Clone, Copy, PartialEq, Eq)]
enum Busy {
    Idle,
    Login,
    Account,
    Update,
}

#[derive(Clone, Copy, PartialEq, Eq)]
enum View {
    Login,
    Register,
    ChangePassword,
}

impl View {
    fn title(self) -> &'static str {
        match self {
            Self::Login => "登录",
            Self::Register => "注册账号",
            Self::ChangePassword => "修改密码",
        }
    }

    fn submit(self) -> &'static str {
        match self {
            Self::Login => "登录并启动游戏",
            Self::Register => "注册",
            Self::ChangePassword => "确认修改",
        }
    }

    fn fields(self) -> &'static [(u16, &'static str)] {
        match self {
            Self::Login => &[],
            Self::Register => &[
                (ID_ACCOUNT, "账号"),
                (ID_NEW_PASSWORD, "密码"),
                (ID_CONFIRM, "确认密码"),
                (ID_QQ, "QQ（选填）"),
            ],
            Self::ChangePassword => &[
                (ID_ACCOUNT, "账号"),
                (ID_OLD_PASSWORD, "原密码"),
                (ID_NEW_PASSWORD, "新密码"),
                (ID_CONFIRM, "确认新密码"),
            ],
        }
    }
}

enum News {
    Hidden,
    Hint(String),
    Text,
}

#[derive(Default)]
struct UpdateJob {
    id: u32,
    cancel: Arc<AtomicBool>,
    running: Arc<AtomicBool>,
}

struct MainWindow<'a> {
    frame: Frame<'a>,
    client_dir: PathBuf,
    data_dir: PathBuf,
    config: LauncherConfig,
    client: GatewayClient,
    state: RefCell<LauncherState>,
    stage: RefCell<skin::Bitmap>,
    server_name: RefCell<String>,
    channels: RefCell<String>,
    news: RefCell<News>,
    view: Cell<View>,
    tone: Cell<skin::Color>,
    permille: Cell<Option<u64>>,
    cdk_enabled: Cell<bool>,
    busy: Cell<Busy>,
    update: RefCell<UpdateJob>,
}

impl MainWindow<'_> {
    fn ui(&self) -> &Ui {
        self.frame.ui
    }

    fn run(&self) {
        let window: &dyn Window = self;
        unsafe {
            let size = (WIDTH, HEIGHT);
            let hwnd = self
                .ui()
                .create_window(null_mut(), APP_TITLE, size, &window);
            if hwnd.is_null() {
                return fatal("无法创建登录器窗口。");
            }
            self.build(&Builder {
                skin: &self.ui().skin,
                parent: hwnd,
            });
            self.start(hwnd);
            ShowWindow(hwnd, SW_SHOW);

            let mut msg: MSG = zeroed();
            while GetMessageW(&mut msg, null_mut(), 0, 0) > 0 {
                // A focused multi-line edit answers Esc by closing its parent window.
                if msg.message == WM_KEYDOWN && msg.wParam == VK_ESCAPE as WPARAM {
                    if self.busy.get() == Busy::Idle && self.view.get() != View::Login {
                        self.open_view(hwnd, View::Login);
                    }
                    continue;
                }
                if IsDialogMessageW(hwnd, &msg) == 0 {
                    TranslateMessage(&msg);
                    DispatchMessageW(&msg);
                }
            }
        }
    }

    fn build(&self, ui: &Builder) {
        const X: i32 = PANE_LEFT;
        let password = ES_PASSWORD as u32;

        ui.label(ID_USERNAME_LABEL, "账号", (X, 86, PANE_WIDTH, 18));
        ui.field(ID_USERNAME, 0, (X, 106, PANE_WIDTH));
        ui.label(ID_PASSWORD_LABEL, "密码", (X, 150, PANE_WIDTH, 18));
        ui.field(ID_PASSWORD, password, (X, 170, PANE_WIDTH));
        ui.checkbox(ID_REMEMBER_USERNAME, "记住账号", (X, 216, 92, 24));
        ui.checkbox(ID_REMEMBER_PASSWORD, "记住密码", (X + 104, 216, 92, 24));

        for (id, style) in [
            (ID_ACCOUNT, 0),
            (ID_OLD_PASSWORD, password),
            (ID_NEW_PASSWORD, password),
            (ID_CONFIRM, password),
            (ID_QQ, ES_NUMBER as u32),
        ] {
            ui.label(id + LABEL, "", (X, 0, PANE_WIDTH, 18));
            ui.field(id, style, (X, 0, PANE_WIDTH));
        }

        ui.message((X, 248, PANE_WIDTH, 40));
        ui.button(ID_OK, "", Look::Gold, (X, 300, PANE_WIDTH, 48));
        ui.button(ID_BACK, "← 返回登录", Look::LinkGold, (X - 6, 14, 92, 24));
        let middle = X + PANE_WIDTH / 2;
        let saved = self.state.borrow().username.is_some();
        // Someone without a saved account most likely has none yet.
        let register = if saved { Look::Link } else { Look::LinkGold };
        ui.button(
            ID_REGISTER,
            "注册账号",
            register,
            (middle - 84, 362, 76, 26),
        );
        let bounds = (middle + 8, 362, 76, 26);
        ui.button(ID_CHANGE_PASSWORD, "修改密码", Look::Link, bounds);

        let bounds = (X, TOOLS_TOP, 0, 32);
        ui.button(ID_CDK, "CDK 兑换", Look::Plain, bounds);
        if self.config.assist_enabled {
            ui.button(ID_ASSIST, "内辅设置", Look::Plain, bounds);
        }
        if self.config.hot_update_enabled {
            ui.button(ID_UPDATE, "检查更新", Look::Plain, bounds);
        }

        if self.config.announcement_enabled {
            // Without a scroll bar, as Windows cannot draw a dark one everywhere.
            let style = WS_TABSTOP | (ES_MULTILINE | ES_READONLY | ES_AUTOVSCROLL) as u32;
            let bounds = (NEWS.0 + 14, NEWS.1 + 31, NEWS.2 - 34, NEWS.3 - 40);
            let edit = ui.control("EDIT", "", style, Look::News, ID_ANNOUNCEMENT, bounds);
            send(edit, EM_SETMARGINS, EDIT_MARGINS, 0);
            show(ui.parent, ID_ANNOUNCEMENT, false);
            unsafe { SetWindowSubclass(edit, Some(news_proc), 1, 0) };
        }

        ui.control("STATIC", "", SS_OWNERDRAW, Look::Status, ID_STATUS, STATUS);
        let (look, id) = (Look::RailNote, ID_GAME_CLIENT);
        ui.control("STATIC", "", SS_OWNERDRAW, look, id, GAME_CLIENT);
        let bounds = (WIDTH - 88, RAIL_TOP + 6, 76, 24);
        ui.button(ID_CANCEL_UPDATE, "取消更新", Look::LinkOnRail, bounds);
        show(ui.parent, ID_CANCEL_UPDATE, false);

        ui.title_button(ID_MINIMIZE, Look::Minimize, "最小化", WIDTH - 88);
        ui.title_button(ID_CLOSE, Look::Close, "关闭", WIDTH - 44);
    }

    fn start(&self, hwnd: HWND) {
        let state = self.state.borrow().clone();
        set_text(hwnd, ID_USERNAME, state.username.as_deref().unwrap_or(""));
        set_text(hwnd, ID_PASSWORD, state.password.as_deref().unwrap_or(""));
        set_checked(hwnd, ID_REMEMBER_USERNAME, state.remember_username);
        set_checked(hwnd, ID_REMEMBER_PASSWORD, state.remember_password);
        self.arrange_tools(hwnd);
        self.open_view(hwnd, View::Login);

        let (client, dir) = (self.client.clone(), self.data_dir.clone());
        spawn(hwnd, move |ui| {
            let config = client.config();
            let published = config.as_ref().ok().map(|c| c.background_sha256.clone());
            ui.post(Event::Config(config));
            if let Some(published) = published {
                if let Ok(change) = background::sync(&client, &dir, published.as_deref()) {
                    ui.post(Event::Background(change));
                }
            }
        });

        if self.config.hot_update_enabled {
            self.start_update(hwnd);
        } else {
            self.status(hwnd, skin::BRONZE, "请登录");
            let (config, dir) = (self.config.clone(), self.client_dir.clone());
            spawn(hwnd, move |ui| {
                ui.post(Event::GameClient(inspect_game(&config, &dir)))
            });
        }
    }

    fn open_view(&self, hwnd: HWND, view: View) {
        let skin = &self.ui().skin;
        self.view.set(view);
        let login = view == View::Login;
        for id in [
            ID_USERNAME_LABEL,
            ID_USERNAME,
            ID_PASSWORD_LABEL,
            ID_PASSWORD,
            ID_REMEMBER_USERNAME,
            ID_REMEMBER_PASSWORD,
            ID_REGISTER,
            ID_CHANGE_PASSWORD,
            ID_ASSIST,
            ID_UPDATE,
        ] {
            show(hwnd, id, login);
        }
        show(hwnd, ID_CDK, login && self.cdk_enabled.get());
        show(hwnd, ID_BACK, !login);
        for id in [
            ID_ACCOUNT,
            ID_OLD_PASSWORD,
            ID_NEW_PASSWORD,
            ID_CONFIRM,
            ID_QQ,
        ] {
            let row = view.fields().iter().position(|field| field.0 == id);
            if let Some(row) = row {
                let y = 84 + 64 * row as i32;
                set_text(hwnd, id + LABEL, view.fields()[row].1);
                place(skin, hwnd, id + LABEL, (PANE_LEFT, y, PANE_WIDTH, 18));
                let bounds = (PANE_LEFT + 11, y + 28, PANE_WIDTH - 22, 20);
                place(skin, hwnd, id, bounds);
            }
            set_text(hwnd, id, "");
            Look::Field.apply(item(hwnd, id));
            show(hwnd, id + LABEL, row.is_some());
            show(hwnd, id, row.is_some());
        }

        let (message, submit) = if login { (248, 300) } else { (340, 392) };
        place(skin, hwnd, ID_MESSAGE, (PANE_LEFT, message, PANE_WIDTH, 40));
        // Four more pixels on each side for the focus ring.
        let bounds = (PANE_LEFT - 4, submit - 4, PANE_WIDTH + 8, 56);
        place(skin, hwnd, ID_OK, bounds);
        set_text(hwnd, ID_OK, view.submit());

        match view {
            View::Login => {
                self.reset_message(hwnd);
                self.focus_login(hwnd);
            }
            View::Register => {
                let note = "注册成功后回到登录页，账号会自动填好。";
                self.ui().show_message(hwnd, Look::Note, note);
                focus(hwnd, ID_ACCOUNT);
            }
            View::ChangePassword => {
                self.ui().show_message(hwnd, Look::Note, "");
                let username = text(hwnd, ID_USERNAME);
                set_text(hwnd, ID_ACCOUNT, &username);
                let known = !username.is_empty();
                focus(hwnd, if known { ID_OLD_PASSWORD } else { ID_ACCOUNT });
            }
        }
        redraw(hwnd);
    }

    fn arrange_tools(&self, hwnd: HWND) {
        let tools: Vec<u16> = [ID_CDK, ID_ASSIST, ID_UPDATE]
            .into_iter()
            .filter(|&id| !item(hwnd, id).is_null() && (id != ID_CDK || self.cdk_enabled.get()))
            .collect();
        let count = tools.len().max(1) as i32;
        let width = (PANE_WIDTH - 8 * (count - 1)) / count;
        for (i, id) in (0..).zip(tools) {
            let bounds = (PANE_LEFT + i * (width + 8), TOOLS_TOP, width, 32);
            place(&self.ui().skin, hwnd, id, bounds);
        }
        show(
            hwnd,
            ID_CDK,
            self.cdk_enabled.get() && self.view.get() == View::Login,
        );
    }

    fn focus_login(&self, hwnd: HWND) {
        let id = if text(hwnd, ID_USERNAME).is_empty() {
            ID_USERNAME
        } else if text(hwnd, ID_PASSWORD).is_empty() {
            ID_PASSWORD
        } else {
            ID_OK // so that Enter starts the game right away
        };
        focus(hwnd, id);
    }

    fn reset_message(&self, hwnd: HWND) {
        let note = if is_checked(hwnd, ID_REMEMBER_PASSWORD) {
            PLAINTEXT_NOTE
        } else {
            ""
        };
        self.ui().show_message(hwnd, Look::Note, note);
    }

    fn fail(&self, hwnd: HWND, message: &str) {
        self.ui().show_message(hwnd, Look::Error, message);
    }

    fn status(&self, hwnd: HWND, tone: skin::Color, message: &str) {
        self.tone.set(tone);
        set_text(hwnd, ID_STATUS, message);
        self.invalidate(hwnd, (0, RAIL_TOP - 3, WIDTH, HEIGHT - RAIL_TOP + 3));
        unsafe { InvalidateRect(item(hwnd, ID_STATUS), null(), 0) };
    }

    fn invalidate(&self, hwnd: HWND, bounds: Bounds) {
        unsafe { InvalidateRect(hwnd, &self.ui().skin.rect(bounds), 0) };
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
            ID_UPDATE,
            ID_BACK,
            ID_ACCOUNT,
            ID_OLD_PASSWORD,
            ID_NEW_PASSWORD,
            ID_CONFIRM,
            ID_QQ,
        ] {
            enable(hwnd, id, busy == Busy::Idle);
        }
        let submit = match busy {
            Busy::Idle => self.view.get().submit(),
            Busy::Login => "正在登录…",
            Busy::Account => "正在提交…",
            Busy::Update => "更新中…",
        };
        set_text(hwnd, ID_OK, submit);
        let updating = busy == Busy::Update;
        let bounds = if updating { STATUS_UPDATING } else { STATUS };
        show(hwnd, ID_GAME_CLIENT, !updating);
        place(&self.ui().skin, hwnd, ID_STATUS, bounds);
        show(hwnd, ID_CANCEL_UPDATE, updating);
        if busy == Busy::Idle && self.view.get() == View::Login {
            // Windows drops the keyboard focus when the focused control is disabled.
            self.focus_login(hwnd);
        }
    }

    fn login(&self, hwnd: HWND) {
        let username = text(hwnd, ID_USERNAME).trim().to_owned();
        let password = text(hwnd, ID_PASSWORD);
        if username.is_empty() || password.is_empty() {
            let (id, message) = if username.is_empty() {
                (ID_USERNAME, "请输入账号。")
            } else {
                (ID_PASSWORD, "请输入密码。")
            };
            self.fail(hwnd, message);
            return reject(hwnd, id);
        }
        if let Err(e) = launch::find_game(&self.config, &self.client_dir) {
            return self.fail(hwnd, &e.to_string());
        }

        self.reset_message(hwnd);
        self.set_busy(hwnd, Busy::Login);
        self.status(hwnd, skin::GOLD, "正在登录…");
        let (client, config) = (self.client.clone(), self.config.clone());
        let dir = self.client_dir.clone();
        spawn(hwnd, move |ui| {
            let result = client
                .login(&username, &password)
                .map_err(|e| LoginFailure {
                    message: e.to_string(),
                    rejected: matches!(
                        e,
                        GatewayError::Api {
                            status: 400 | 401 | 404 | 422,
                            ..
                        }
                    ),
                })
                .and_then(|login| {
                    launch::prepare(&client, &config, &dir, login)
                        .and_then(|plan| launch::start(&plan))
                        .map_err(|e| LoginFailure {
                            message: e.to_string(),
                            rejected: false,
                        })
                });
            ui.post(Event::Login(result));
        });
    }

    fn login_finished(&self, hwnd: HWND, result: Result<(), LoginFailure>) {
        let state = LauncherState::new(
            text(hwnd, ID_USERNAME).trim(),
            &text(hwnd, ID_PASSWORD),
            is_checked(hwnd, ID_REMEMBER_USERNAME),
            is_checked(hwnd, ID_REMEMBER_PASSWORD),
        );
        self.set_busy(hwnd, Busy::Idle);
        match result {
            Ok(()) => {
                self.status(hwnd, skin::GREEN, "游戏已启动");
                self.save_state(hwnd, state);
                unsafe { ShowWindow(hwnd, SW_MINIMIZE) };
            }
            Err(failure) => {
                self.status(hwnd, skin::RED, "登录失败");
                if failure.rejected {
                    reject(hwnd, ID_PASSWORD);
                }
                self.fail(hwnd, &failure.message);
            }
        }
    }

    fn save_state(&self, hwnd: HWND, state: LauncherState) {
        if *self.state.borrow() == state {
            return;
        }
        match state.save(&self.data_dir) {
            Ok(()) => *self.state.borrow_mut() = state,
            Err(e) => self.fail(hwnd, &format!("无法保存 {STATE_FILE}：{e}")),
        }
    }

    fn remember_toggled(&self, hwnd: HWND, id: u16) {
        if is_checked(hwnd, id) {
            if id == ID_REMEMBER_PASSWORD {
                set_checked(hwnd, ID_REMEMBER_USERNAME, true);
                self.ui().show_message(hwnd, Look::Warning, PLAINTEXT_NOTE);
            }
            return;
        }
        if id == ID_REMEMBER_USERNAME {
            set_checked(hwnd, ID_REMEMBER_PASSWORD, false);
        }
        self.reset_message(hwnd);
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
            drop(job);
            return self.status(hwnd, skin::BRONZE, "正在停止上一次更新，请稍后再试");
        }
        *job = UpdateJob {
            id: job.id + 1,
            cancel: Arc::default(),
            running: Arc::new(AtomicBool::new(true)),
        };
        let (id, cancel, running) = (job.id, job.cancel.clone(), job.running.clone());
        drop(job);

        self.set_busy(hwnd, Busy::Update);
        self.permille.set(Some(0));
        self.status(hwnd, skin::GOLD, "正在检查更新…");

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
        self.permille.set(None);
        self.set_busy(hwnd, Busy::Idle);
        let message = "已取消更新，再次点击“检查更新”可继续下载";
        self.status(hwnd, skin::BRONZE, message);
    }

    fn update_finished(&self, hwnd: HWND, result: Result<Option<usize>, GatewayError>) {
        self.permille.set(None);
        self.set_busy(hwnd, Busy::Idle);
        let (tone, message) = match result {
            Ok(None) => (skin::BRONZE, "服务器未开启热更新，可直接登录".into()),
            Ok(Some(0)) => (skin::GREEN, "已是最新版本，请登录".into()),
            Ok(Some(count)) => (
                skin::GREEN,
                format!("更新完成，共更新 {count} 个文件，请登录"),
            ),
            Err(e) => {
                self.fail(hwnd, &format!("更新失败：{e}"));
                (skin::RED, "更新失败，可点击“检查更新”重试".into())
            }
        };
        self.status(hwnd, tone, &message);
    }

    fn submit_account(&self, hwnd: HWND) {
        let view = self.view.get();
        let username = text(hwnd, ID_ACCOUNT).trim().to_owned();
        let old = text(hwnd, ID_OLD_PASSWORD);
        let new = text(hwnd, ID_NEW_PASSWORD);
        let qq = text(hwnd, ID_QQ);

        let problem = if username.is_empty() {
            Some((ID_ACCOUNT, "请输入账号。"))
        } else if view == View::ChangePassword && old.is_empty() {
            Some((ID_OLD_PASSWORD, "请输入原密码。"))
        } else if new.is_empty() {
            Some((ID_NEW_PASSWORD, "请输入密码。"))
        } else if new != text(hwnd, ID_CONFIRM) {
            Some((ID_CONFIRM, "两次输入的密码不一致。"))
        } else {
            None
        };
        if let Some((field, message)) = problem {
            self.fail(hwnd, message);
            return reject(hwnd, field);
        }

        self.ui().show_message(hwnd, Look::Note, "");
        self.set_busy(hwnd, Busy::Account);
        let client = self.client.clone();
        spawn(hwnd, move |ui| {
            ui.post(Event::Account(if view == View::Register {
                client.register(&username, &new, &qq)
            } else {
                client.change_password(&username, &old, &new)
            }));
        });
    }

    fn account_finished(&self, hwnd: HWND, result: Result<(), GatewayError>) {
        let view = self.view.get();
        self.set_busy(hwnd, Busy::Idle);
        if let Err(e) = result {
            focus(hwnd, ID_ACCOUNT);
            return self.fail(hwnd, &e.to_string());
        }
        let username = text(hwnd, ID_ACCOUNT).trim().to_owned();
        set_text(hwnd, ID_USERNAME, &username);
        set_text(hwnd, ID_PASSWORD, "");
        let saved = self.state.borrow().clone();
        if saved.username.as_deref() == Some(&username) && saved.password.is_some() {
            let password = None;
            self.save_state(hwnd, LauncherState { password, ..saved });
        }
        self.open_view(hwnd, View::Login);
        let message = if view == View::Register {
            "注册成功，请登录。"
        } else {
            "密码修改成功，请使用新密码登录。"
        };
        self.ui().show_message(hwnd, Look::Success, message);
    }

    fn cdk_dialog(&self, hwnd: HWND) {
        let dialog = CdkDialog {
            frame: Frame::new(self.ui()),
            client: self.client.clone(),
            busy: Cell::new(CdkBusy::Idle),
        };
        dialog.show(
            hwnd,
            text(hwnd, ID_USERNAME).trim(),
            &text(hwnd, ID_PASSWORD),
        );
    }

    fn assist_dialog(&self, hwnd: HWND) {
        match AssistConfig::load(&self.data_dir) {
            Ok(config) => {
                let dialog = AssistDialog {
                    frame: Frame::new(self.ui()),
                    dir: self.data_dir.clone(),
                    config: RefCell::new(config),
                };
                dialog.show(hwnd);
            }
            Err(e) => self.fail(hwnd, &format!("无法读取 {ASSIST_FILE}：{e}")),
        }
    }

    fn set_news(&self, hwnd: HWND, news: News) {
        if !self.config.announcement_enabled {
            return;
        }
        show(hwnd, ID_ANNOUNCEMENT, matches!(news, News::Text));
        *self.news.borrow_mut() = news;
        self.invalidate(hwnd, (0, 0, skin::STAGE.0, skin::STAGE.1));
    }

    /// Total and visible lines of the announcement, and the first visible one.
    fn news_lines(&self, hwnd: HWND) -> (i32, i32, i32) {
        let edit = item(hwnd, ID_ANNOUNCEMENT);
        let skin = &self.ui().skin;
        let line = skin::with_dc(edit, |hdc| skin.text_height(hdc, skin.body, "字", 1000));
        (
            send(edit, EM_GETLINECOUNT, 0, 0) as i32,
            (skin::client_rect(edit).bottom / line.max(1)).max(1),
            send(edit, EM_GETFIRSTVISIBLELINE, 0, 0) as i32,
        )
    }

    fn news_track(&self) -> RECT {
        let bounds = (NEWS.0 + NEWS.2 - 12, NEWS.1 + 31, 4, NEWS.3 - 40);
        self.ui().skin.rect(bounds)
    }

    fn paint_stage(&self, hwnd: HWND, hdc: HDC) {
        let skin = &self.ui().skin;
        self.stage.borrow().draw(hdc);
        skin.paint_logo(hdc, 24, 22, 34);

        const NAME_WIDTH: i32 = 410;
        let name = self.server_name.borrow();
        let width = skin.scale(NAME_WIDTH);
        let font = skin
            .titles
            .into_iter()
            .find(|&font| skin.text_width(hdc, font, &name) <= width);
        let channels = self.channels.borrow();
        // Two lines at most: a very long name takes the place of the channels.
        let (top, height) = match (font, channels.is_empty()) {
            (Some(_), true) => (24, 30),
            (Some(_), false) => (18, 28),
            (None, _) => (18, 42),
        };
        let mut area = skin.rect((70, top, NAME_WIDTH, height));
        let flags = DT_NOPREFIX | DT_END_ELLIPSIS;
        if let Some(font) = font {
            let flags = flags | DT_SINGLELINE | DT_VCENTER;
            skin::draw_text(hdc, font, skin::TEXT, &mut area, &name, flags);
        } else {
            let flags = flags | DT_WORDBREAK | DT_EDITCONTROL;
            skin::draw_text(hdc, skin.titles[2], skin::TEXT, &mut area, &name, flags);
        }
        if font.is_some() && !channels.is_empty() {
            let mut area = skin.rect((70, 47, NAME_WIDTH, 18));
            let flags = flags | DT_SINGLELINE | DT_VCENTER;
            let text = format!("线路：{channels}");
            skin::draw_text(hdc, skin.small, skin::TEXT_SOFT, &mut area, &text, flags);
        }

        match &*self.news.borrow() {
            News::Hidden => {}
            News::Hint(hint) => {
                let mut area = skin.rect((24, RAIL_TOP - 40, 460, 24));
                let flags = flags | DT_SINGLELINE | DT_VCENTER;
                skin::draw_text(hdc, skin.small, skin::TEXT_SOFT, &mut area, hint, flags);
            }
            News::Text => {
                let canvas = skin::Canvas::new(hdc);
                canvas.round(skin.rect(NEWS), skin.scale(4) as f32, skin::NEWS, 0x3D311F);
                drop(canvas);
                let mut area = skin.rect((NEWS.0 + 14, NEWS.1 + 8, 200, 18));
                let flags = flags | DT_SINGLELINE | DT_VCENTER;
                let title = "服务器公告";
                skin::draw_text(hdc, skin.small, skin::BRONZE, &mut area, title, flags);

                let (total, visible, first) = self.news_lines(hwnd);
                if total > visible {
                    let track = self.news_track();
                    let height = track.bottom - track.top;
                    let thumb = (height * visible / total).max(skin.scale(16));
                    let first = first.min(total - visible);
                    let top = track.top + (height - thumb) * first / (total - visible);
                    let bottom = top + thumb;
                    skin::fill(hdc, track, skin::LINE);
                    skin::fill(
                        hdc,
                        RECT {
                            top,
                            bottom,
                            ..track
                        },
                        0x735A35,
                    );
                }
            }
        }
    }

    fn paint_rail(&self, hdc: HDC) {
        let skin = &self.ui().skin;
        let rail = (0, RAIL_TOP, WIDTH, HEIGHT - RAIL_TOP);
        skin::fill(hdc, skin.rect(rail), skin::WELL);
        skin::fill(hdc, skin.rect((0, RAIL_TOP, WIDTH, 1)), skin::LINE);
        let dot = skin.rect((20, RAIL_TOP + 15, 7, 7));
        skin::Canvas::new(hdc).dot(dot, self.tone.get());
        if let Some(permille) = self.permille.get() {
            let mut bar = skin.rect((0, RAIL_TOP - 1, WIDTH, 3));
            skin::fill(hdc, bar, skin::LINE);
            bar.right = (i64::from(bar.right) * permille.min(1000) as i64 / 1000) as i32;
            skin::fill(hdc, bar, skin::GOLD);
            let mut area = skin.rect((WIDTH - 168, RAIL_TOP + 6, 68, 24));
            let flags = DT_RIGHT | DT_SINGLELINE | DT_VCENTER | DT_NOPREFIX;
            let text = format!("{}%", permille / 10);
            skin::draw_text(hdc, skin.small, skin::TEXT_SOFT, &mut area, &text, flags);
        }
    }
}

fn inspect_game(config: &LauncherConfig, dir: &Path) -> Option<Compatibility> {
    let executable = launch::find_game(config, dir).ok()?;
    Compatibility::of_file(&executable).ok()
}

/// Subclass procedure of the announcement: its parent draws the scroll position.
unsafe extern "system" fn news_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
    _id: usize,
    _data: usize,
) -> LRESULT {
    let result = if msg == WM_MOUSEWHEEL {
        let notches = (wparam >> 16) as i16 as isize;
        send(hwnd, EM_LINESCROLL, 0, -notches * 3 / 120);
        0
    } else {
        DefSubclassProc(hwnd, msg, wparam, lparam)
    };
    let dragging = msg == WM_MOUSEMOVE && wparam & 1 != 0;
    if dragging || matches!(msg, WM_MOUSEWHEEL | WM_KEYDOWN | EM_LINESCROLL | WM_SETTEXT) {
        InvalidateRect(GetParent(hwnd), null(), 0);
    }
    result
}

const PROGRESS_INTERVAL: Duration = Duration::from_millis(100);

impl Window for MainWindow<'_> {
    fn frame(&self) -> &Frame<'_> {
        &self.frame
    }

    fn is_title_bar(&self, x: i32, y: i32) -> bool {
        let (left, top, width, height) = NEWS;
        let news = (left..left + width).contains(&x) && (top..top + height).contains(&y);
        y < TITLE_BAR || (x < skin::STAGE.0 && y < skin::STAGE.1 && !news)
    }

    fn paint(&self, hwnd: HWND, hdc: HDC) {
        let skin = &self.ui().skin;
        self.paint_stage(hwnd, hdc);
        let mut area = skin.rect((PANE_LEFT, 44, PANE_WIDTH, 30));
        let flags = DT_SINGLELINE | DT_VCENTER | DT_NOPREFIX;
        let title = self.view.get().title();
        skin::draw_text(hdc, skin.titles[1], skin::TEXT, &mut area, title, flags);
        let tools = [ID_CDK, ID_ASSIST, ID_UPDATE]
            .into_iter()
            .any(|id| unsafe { IsWindowVisible(item(hwnd, id)) } != 0);
        if tools {
            let line = skin.rect((PANE_LEFT, TOOLS_TOP - 16, PANE_WIDTH, 1));
            skin::fill(hdc, line, skin::LINE);
        }
        self.paint_rail(hdc);
    }

    fn mouse(&self, hwnd: HWND, msg: u32, x: i32, y: i32) {
        let captured = unsafe { GetCapture() } == hwnd;
        match msg {
            WM_LBUTTONDOWN if matches!(*self.news.borrow(), News::Text) => {
                let track = self.news_track();
                let mut grip = skin::inset(track, -self.ui().skin.scale(6));
                (grip.top, grip.bottom) = (track.top, track.bottom);
                if !skin::contains(grip, x, y) {
                    return;
                }
                unsafe { SetCapture(hwnd) };
            }
            WM_MOUSEMOVE if captured => {}
            WM_LBUTTONUP if captured => {
                unsafe { ReleaseCapture() };
                return;
            }
            _ => return,
        }
        let (total, visible, first) = self.news_lines(hwnd);
        let track = self.news_track();
        let height = (track.bottom - track.top).max(1);
        let target = (y - track.top).clamp(0, height) * total / height - visible / 2;
        let target = target.clamp(0, (total - visible).max(0));
        let edit = item(hwnd, ID_ANNOUNCEMENT);
        send(edit, EM_LINESCROLL, 0, (target - first) as LPARAM);
    }

    fn command(&self, hwnd: HWND, id: u16, code: u32) {
        if code == EN_CHANGE {
            // The player is correcting the input the error was about.
            if Look::of(item(hwnd, ID_MESSAGE)) == Look::Error {
                if self.view.get() == View::Login {
                    self.reset_message(hwnd);
                } else {
                    self.ui().show_message(hwnd, Look::Note, "");
                }
            }
            return;
        }
        if code != BN_CLICKED {
            return;
        }
        match (self.busy.get(), id) {
            (Busy::Update, ID_CANCEL_UPDATE) => self.cancel_update(hwnd),
            (Busy::Idle, ID_OK) if self.view.get() == View::Login => self.login(hwnd),
            (Busy::Idle, ID_OK) => self.submit_account(hwnd),
            (Busy::Idle, ID_BACK) => self.open_view(hwnd, View::Login),
            (Busy::Idle, ID_UPDATE) => self.start_update(hwnd),
            (Busy::Idle, ID_REGISTER) => self.open_view(hwnd, View::Register),
            (Busy::Idle, ID_CHANGE_PASSWORD) => self.open_view(hwnd, View::ChangePassword),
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
                    self.server_name.replace(config.server_name.clone());
                }
                self.channels.replace(config.channel_names().join("、"));
                let news = match config.announcement.trim() {
                    "" => News::Hidden,
                    text => {
                        let text = text.replace("\r\n", "\n").replace('\n', "\r\n");
                        set_text(hwnd, ID_ANNOUNCEMENT, &text);
                        News::Text
                    }
                };
                self.set_news(hwnd, news);
                self.cdk_enabled.set(config.cdk_enabled);
                self.arrange_tools(hwnd);
                redraw(hwnd);
            }
            Event::Config(Err(e)) => {
                self.set_news(hwnd, News::Hint(format!("公告获取失败：{e}")));
            }
            Event::Background(change) => {
                let picture = match &change {
                    background::Change::None => return,
                    background::Change::BuiltIn => None,
                    background::Change::Custom(data) => Some(data.as_slice()),
                };
                self.stage.replace(self.ui().skin.stage(picture));
                self.invalidate(hwnd, (0, 0, skin::STAGE.0, skin::STAGE.1));
            }
            Event::GameClient(compatibility) => {
                let note = compatibility.map_or("", Compatibility::describe);
                set_text(hwnd, ID_GAME_CLIENT, note);
                unsafe { InvalidateRect(item(hwnd, ID_GAME_CLIENT), null(), 0) };
            }
            Event::Login(result) => self.login_finished(hwnd, result),
            Event::Account(result) => self.account_finished(hwnd, result),
            Event::UpdateProgress(id, p) if id == self.update.borrow().id => {
                let action = match p.phase {
                    UpdatePhase::Checking => "正在校验",
                    UpdatePhase::Downloading => "正在下载",
                };
                let mib = |bytes| bytes as f64 / (1024.0 * 1024.0);
                let permille = p.done.saturating_mul(1000) / p.total.max(1);
                self.permille.set(Some(permille));
                let (done, total) = (mib(p.done), mib(p.total));
                let message = format!("{action} {}（{done:.1}/{total:.1} MB）", p.file);
                self.status(hwnd, skin::GOLD, &message);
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

const ID_CDK_USERNAME: u16 = 400;
const ID_CDK_PASSWORD: u16 = 401;
const ID_CDK_CHARACTER: u16 = 402;
const ID_CDK_QUERY: u16 = 403;
const ID_CDK_CODE: u16 = 404;
const ID_CDK_SWITCH: u16 = 405;
const ID_CDK_CURRENT: u16 = 406;
const CDK_WIDTH: i32 = 400;
const CDK_BELOW: i32 = 268;
const NO_CHARACTER: u32 = 0;

#[derive(Clone, Copy, PartialEq, Eq)]
enum CdkBusy {
    Idle,
    Query,
    Redeem,
}

struct CdkDialog<'a> {
    frame: Frame<'a>,
    client: GatewayClient,
    busy: Cell<CdkBusy>,
}

impl CdkDialog<'_> {
    fn show(&self, owner: HWND, username: &str, password: &str) {
        const X: i32 = DIALOG_MARGIN;
        const INNER: i32 = CDK_WIDTH - 2 * X;
        let known = !username.is_empty() && !password.is_empty();
        let size = (CDK_WIDTH, Self::top(!known) + CDK_BELOW);
        self.frame.ui.run_modal(owner, "CDK 兑换", size, self, |b| {
            let current = format!("账号：{username}");
            b.label(ID_CDK_CURRENT, &current, (X, 51, 270, 20));
            b.button(
                ID_CDK_SWITCH,
                "更换账号",
                Look::LinkGold,
                (CDK_WIDTH - X - 70, 46, 76, 26),
            );
            b.label(ID_CDK_USERNAME + LABEL, "账号", (X, 46, INNER, 18));
            b.field(ID_CDK_USERNAME, 0, (X, 66, INNER));
            b.label(ID_CDK_PASSWORD + LABEL, "密码", (X, 110, INNER, 18));
            b.field(ID_CDK_PASSWORD, ES_PASSWORD as u32, (X, 130, INNER));
            b.label(ID_CDK_CHARACTER + LABEL, "收货角色", (X, 0, INNER, 18));
            b.combo(ID_CDK_CHARACTER, (X, 0, INNER - 92, 36));
            b.button(ID_CDK_QUERY, "查询角色", Look::Plain, (X, 0, 84, 36));
            b.label(ID_CDK_CODE + LABEL, "兑换码", (X, 0, INNER, 18));
            b.field(ID_CDK_CODE, 0, (X, 0, INNER));
            b.message((X, 0, INNER, 76));
            b.button(ID_OK, "立即兑换", Look::GoldSmall, (X, 0, 90, 32));
            b.button(ID_CANCEL, "关闭", Look::Plain, (X, 0, 84, 32));

            set_text(b.parent, ID_CDK_USERNAME, username);
            set_text(b.parent, ID_CDK_PASSWORD, password);
            self.fill(b.parent, None);
            self.arrange(b.parent, !known);
            if known {
                self.query(b.parent);
            } else {
                focus(
                    b.parent,
                    if username.is_empty() {
                        ID_CDK_USERNAME
                    } else {
                        ID_CDK_PASSWORD
                    },
                );
            }
        });
    }

    /// Where the part below the account starts.
    fn top(edit_account: bool) -> i32 {
        if edit_account {
            174
        } else {
            82
        }
    }

    /// The account inputs stay out of the way while the ones from the main window are used.
    fn arrange(&self, hwnd: HWND, edit_account: bool) {
        const X: i32 = DIALOG_MARGIN;
        const INNER: i32 = CDK_WIDTH - 2 * X;
        let skin = &self.frame.ui.skin;
        for id in [ID_CDK_CURRENT, ID_CDK_SWITCH] {
            show(hwnd, id, !edit_account);
        }
        for id in [ID_CDK_USERNAME, ID_CDK_PASSWORD] {
            show(hwnd, id, edit_account);
            show(hwnd, id + LABEL, edit_account);
        }
        let y = Self::top(edit_account);
        for (id, bounds) in [
            (ID_CDK_CHARACTER + LABEL, (X, y, INNER, 18)),
            (ID_CDK_CHARACTER, (X, y + 20, INNER - 92, 260)),
            (ID_CDK_QUERY, (X + INNER - 84, y + 20, 84, 36)),
            (ID_CDK_CODE + LABEL, (X, y + 64, INNER, 18)),
            (ID_CDK_CODE, (X + 11, y + 92, INNER - 22, 20)),
            (ID_MESSAGE, (X, y + 130, INNER, 76)),
            (ID_CANCEL, (X + INNER - 182, y + 216, 84, 32)),
            (ID_OK, (X + INNER - 90, y + 216, 90, 32)),
        ] {
            place(skin, hwnd, id, bounds);
        }
        let (width, height) = (skin.scale(CDK_WIDTH), skin.scale(y + CDK_BELOW));
        let flags = SWP_NOMOVE | SWP_NOZORDER | SWP_NOACTIVATE;
        unsafe { SetWindowPos(hwnd, null_mut(), 0, 0, width, height, flags) };
        redraw(hwnd);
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

    fn say(&self, hwnd: HWND, look: Look, message: &str) {
        self.frame.ui.show_message(hwnd, look, message);
    }

    fn credentials(&self, hwnd: HWND) -> Option<(String, String)> {
        let username = text(hwnd, ID_CDK_USERNAME).trim().to_owned();
        let password = text(hwnd, ID_CDK_PASSWORD);
        if username.is_empty() || password.is_empty() {
            self.say(hwnd, Look::Error, "请输入账号和密码。");
            reject(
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
        self.say(hwnd, Look::Note, "");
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
            let message = "请先点击“查询角色”，再选择收货角色。";
            self.say(hwnd, Look::Error, message);
            return focus(hwnd, ID_CDK_QUERY);
        }
        let charac_no = send(combo, CB_GETITEMDATA, index as WPARAM, 0) as u32;
        let charac_no = (charac_no != NO_CHARACTER).then_some(charac_no);
        let code = text(hwnd, ID_CDK_CODE).trim().to_owned();
        set_text(hwnd, ID_CDK_CODE, &code);
        if code.is_empty() {
            self.say(hwnd, Look::Error, "请输入兑换码。");
            return reject(hwnd, ID_CDK_CODE);
        }

        self.say(hwnd, Look::Note, "");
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
            ID_CDK_SWITCH,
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

impl Window for CdkDialog<'_> {
    fn frame(&self) -> &Frame<'_> {
        &self.frame
    }

    fn paint(&self, hwnd: HWND, hdc: HDC) {
        self.frame.ui.paint_dialog(hwnd, hdc);
    }

    fn command(&self, hwnd: HWND, id: u16, code: u32) {
        let idle = self.busy.get() == CdkBusy::Idle;
        match id {
            ID_OK if code == BN_CLICKED && idle => self.redeem(hwnd),
            ID_CDK_QUERY if code == BN_CLICKED && idle => self.query(hwnd),
            ID_CDK_SWITCH if code == BN_CLICKED && idle => {
                self.arrange(hwnd, true);
                focus(hwnd, ID_CDK_USERNAME);
            }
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
                        focus(hwnd, ID_CDK_CODE);
                        if characters.is_empty() {
                            let notice = "该账号还没有角色，目前只能兑换点券类奖励。";
                            self.say(hwnd, Look::Warning, notice);
                        }
                    }
                    Err(e) => {
                        self.fill(hwnd, None);
                        if matches!(e, GatewayError::Api { .. }) {
                            self.arrange(hwnd, true);
                            focus(hwnd, ID_CDK_PASSWORD);
                        } else {
                            focus(hwnd, ID_CDK_QUERY);
                        }
                        self.say(hwnd, Look::Error, &e.to_string());
                    }
                }
            }
            Event::Redeem(result) => {
                self.set_busy(hwnd, CdkBusy::Idle);
                focus(hwnd, ID_CDK_CODE);
                match result {
                    Ok(reward) => {
                        set_text(hwnd, ID_CDK_CODE, "");
                        let message = reward.message().replace("\n\n", "\n");
                        self.say(hwnd, Look::Success, &message);
                    }
                    Err(e) => self.say(hwnd, Look::Error, &e.to_string()),
                }
            }
            _ => {}
        }
    }
}

const ID_SWITCH_BASE: u16 = 300;
const ID_HOTKEY_BASE: u16 = 320;
const ID_DEFAULTS: u16 = 340;

/// Every hotkey together with the switch of the feature it triggers.
const HOTKEY_ROWS: [(Switch, Hotkey); 6] = [
    (Switch::OpenWarehouse, Hotkey::OpenWarehouse),
    (Switch::RepairAll, Hotkey::RepairAll),
    (Switch::RepairEquipped, Hotkey::RepairEquipped),
    (Switch::Disassemble, Hotkey::Disassemble),
    (Switch::Sell, Hotkey::Sell),
    (Switch::AutoPickup, Hotkey::AutoPickupToggle),
];

fn switch_id(switch: Switch) -> u16 {
    ID_SWITCH_BASE + switch as u16
}

fn hotkey_id(hotkey: Hotkey) -> u16 {
    ID_HOTKEY_BASE + hotkey as u16
}

struct AssistDialog<'a> {
    frame: Frame<'a>,
    dir: PathBuf,
    config: RefCell<AssistConfig>,
}

impl AssistDialog<'_> {
    fn show(&self, owner: HWND) {
        const X: i32 = DIALOG_MARGIN;
        const RIGHT: i32 = 500 - X;
        self.frame
            .ui
            .run_modal(owner, "内辅设置", (500, 340), self, |b| {
                let check = |switch: Switch, bounds| {
                    b.checkbox(switch_id(switch), switch.label(), bounds);
                };
                check(Switch::Enabled, (X, 46, 110, 24));
                check(Switch::AllowHotkeys, (X + 126, 46, 100, 24));
                for (i, (switch, hotkey)) in (0..).zip(HOTKEY_ROWS) {
                    let (x, y) = (X + i % 2 * 238, 82 + i / 2 * 40);
                    check(switch, (x, y + 4, 110, 24));
                    b.combo(hotkey_id(hotkey), (x + 118, y, 100, 32));
                }
                check(Switch::SkipRoom, (X, 214, 166, 24));
                check(Switch::EpicNoConfirm, (X + 182, 214, 104, 24));
                check(Switch::SssRating, (X + 302, 214, 104, 24));
                b.message((X, 246, RIGHT - X, 34));

                b.button(ID_DEFAULTS, "恢复默认", Look::Plain, (X, 290, 92, 32));
                b.button(ID_CANCEL, "取消", Look::Plain, (RIGHT - 170, 290, 80, 32));
                b.button(ID_OK, "保存", Look::GoldSmall, (RIGHT - 82, 290, 82, 32));
                show(b.parent, ID_MESSAGE, false);
                self.fill(b.parent, &self.config.borrow());
                focus(b.parent, switch_id(Switch::Enabled));
            });
    }

    fn fill(&self, hwnd: HWND, config: &AssistConfig) {
        for switch in Switch::ALL {
            set_checked(hwnd, switch_id(switch), config.is_on(switch));
        }
        for hotkey in Hotkey::ALL {
            let current = config.hotkey(hotkey);
            let mut keys = selectable_keys();
            if !keys.contains(&current) {
                keys.push(current);
            }
            let combo = item(hwnd, hotkey_id(hotkey));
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
        self.apply_master_switch(hwnd);
    }

    fn apply_master_switch(&self, hwnd: HWND) {
        let on = is_checked(hwnd, switch_id(Switch::Enabled));
        for switch in Switch::ALL.into_iter().filter(|&s| s != Switch::Enabled) {
            enable(hwnd, switch_id(switch), on);
        }
        let hotkeys = on && is_checked(hwnd, switch_id(Switch::AllowHotkeys));
        for hotkey in Hotkey::ALL {
            enable(hwnd, hotkey_id(hotkey), hotkeys);
        }
    }

    fn save(&self, hwnd: HWND) {
        let mut config = self.config.borrow().clone();
        for switch in Switch::ALL {
            config.set(switch, is_checked(hwnd, switch_id(switch)));
        }
        for hotkey in Hotkey::ALL {
            let combo = item(hwnd, hotkey_id(hotkey));
            let index = send(combo, CB_GETCURSEL, 0, 0);
            if let Ok(vk) = u8::try_from(send(combo, CB_GETITEMDATA, index as WPARAM, 0)) {
                config.set_hotkey(hotkey, vk);
            }
        }

        let ui = self.frame.ui;
        if let Some((a, b)) = config.hotkey_conflict() {
            let message = format!("“{}”和“{}”使用了相同的热键。", a.label(), b.label());
            return ui.show_message(hwnd, Look::Error, &message);
        }
        match config.save(&self.dir) {
            Ok(()) => close(hwnd),
            Err(e) => {
                let message = format!("无法保存 {ASSIST_FILE}：{e}");
                ui.show_message(hwnd, Look::Error, &message);
            }
        }
    }
}

impl Window for AssistDialog<'_> {
    fn frame(&self) -> &Frame<'_> {
        &self.frame
    }

    fn paint(&self, hwnd: HWND, hdc: HDC) {
        let ui = self.frame.ui;
        ui.paint_dialog(hwnd, hdc);
        let line = ui
            .skin
            .rect((DIALOG_MARGIN, 204, 500 - 2 * DIALOG_MARGIN, 1));
        skin::fill(hdc, line, skin::LINE);
    }

    fn command(&self, hwnd: HWND, id: u16, code: u32) {
        const MASTER: u16 = ID_SWITCH_BASE + Switch::Enabled as u16;
        const HOTKEYS: u16 = ID_SWITCH_BASE + Switch::AllowHotkeys as u16;
        match id {
            ID_OK if code == BN_CLICKED => self.save(hwnd),
            ID_CANCEL => close(hwnd),
            ID_DEFAULTS if code == BN_CLICKED => self.fill(hwnd, &AssistConfig::default()),
            MASTER | HOTKEYS if code == BN_CLICKED => self.apply_master_switch(hwnd),
            _ => {}
        }
    }

    fn event(&self, _hwnd: HWND, _event: Event) {}
}
