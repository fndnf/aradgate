//! The dark look of the launcher. The controls stay the standard Windows ones, which keeps input
//! methods, keyboard navigation and screen readers working; only their appearance is drawn here.
//! What a control looks like is stored in its `GWLP_USERDATA`.

use std::mem::{size_of, zeroed};
use std::ptr::{null, null_mut};
use std::result::Result::Ok; // GDI+ has a constant of the same name

use windows_sys::Win32::Foundation::{HWND, LPARAM, LRESULT, POINT, RECT, WPARAM};
use windows_sys::Win32::Graphics::Dwm::{
    DwmGetWindowAttribute, DwmSetWindowAttribute, DWMWA_BORDER_COLOR,
    DWMWA_VISIBLE_FRAME_BORDER_THICKNESS, DWMWA_WINDOW_CORNER_PREFERENCE,
};
use windows_sys::Win32::Graphics::Gdi::*;
use windows_sys::Win32::Graphics::GdiPlus::*;
use windows_sys::Win32::UI::Controls::*;
use windows_sys::Win32::UI::Input::KeyboardAndMouse::{GetFocus, IsWindowEnabled};
use windows_sys::Win32::UI::Shell::{DefSubclassProc, SHCreateMemStream};
use windows_sys::Win32::UI::WindowsAndMessaging::*;

use crate::wide::wide;

/// 0xRRGGBB
pub type Color = u32;

pub const PANE: Color = 0x101219;
pub const WELL: Color = 0x0A0B10;
pub const NEWS: Color = 0x0D0F15;
pub const LINE: Color = 0x242731;
pub const FRAME: Color = 0x5E492B;
pub const TEXT: Color = 0xF2EDE3;
pub const TEXT_SOFT: Color = 0xC9C2B5;
pub const TEXT_DIM: Color = 0x96918A;
pub const BRONZE: Color = 0xC99D56;
pub const GOLD: Color = 0xF3C15C;
pub const RED: Color = 0xE56B6F;
pub const GREEN: Color = 0x6FD9AB;
const FIELD_LINE: Color = 0x34363F;
const FOCUS: Color = 0xE8B042;
const FOCUS_BRIGHT: Color = 0xFFE28A;
const ON_GOLD: Color = 0x181305;
const DISABLED: Color = 0x5B5952;

/// Size of the picture in device-independent pixels.
pub const STAGE: (i32, i32) = (520, 484);
const BUILT_IN_BACKGROUND: &[u8] = include_bytes!("../resources/background.jpg");

#[derive(Clone, Copy, PartialEq, Eq)]
#[repr(isize)]
pub enum Look {
    Label = 0,
    Field,
    FieldBad,
    News,
    Combo,
    Gold,
    GoldSmall,
    Plain,
    Link,
    LinkGold,
    LinkOnRail,
    Check,
    Minimize,
    Close,
    Status,
    RailNote,
    Note,
    Warning,
    Error,
    Success,
}

impl Look {
    pub fn of(hwnd: HWND) -> Self {
        const ALL: [Look; 20] = [
            Look::Label,
            Look::Field,
            Look::FieldBad,
            Look::News,
            Look::Combo,
            Look::Gold,
            Look::GoldSmall,
            Look::Plain,
            Look::Link,
            Look::LinkGold,
            Look::LinkOnRail,
            Look::Check,
            Look::Minimize,
            Look::Close,
            Look::Status,
            Look::RailNote,
            Look::Note,
            Look::Warning,
            Look::Error,
            Look::Success,
        ];
        let raw = unsafe { GetWindowLongPtrW(hwnd, GWLP_USERDATA) };
        ALL.into_iter()
            .find(|&look| look as isize == raw)
            .unwrap_or(Look::Label)
    }

    pub fn apply(self, hwnd: HWND) {
        unsafe { SetWindowLongPtrW(hwnd, GWLP_USERDATA, self as isize) };
    }

    pub fn is_link(self) -> bool {
        matches!(self, Self::Link | Self::LinkGold | Self::LinkOnRail)
    }

    fn is_field(self) -> bool {
        matches!(self, Self::Field | Self::FieldBad)
    }
}

pub struct Skin {
    pub body: HFONT,
    pub small: HFONT,
    pub action: HFONT,
    /// From the largest to the smallest.
    pub titles: [HFONT; 3],
    dpi: i32,
}

impl Skin {
    pub fn init() -> Self {
        unsafe {
            let mut token = 0;
            let input = GdiplusStartupInput {
                GdiplusVersion: 1,
                ..zeroed()
            };
            // Runs until the process exits. If it fails, only text and plain areas are drawn.
            GdiplusStartup(&mut token, &input, null_mut());

            let screen = GetDC(null_mut());
            let dpi = GetDeviceCaps(screen, LOGPIXELSY as i32);
            let face = pick_font_face(screen);
            ReleaseDC(null_mut(), screen);
            let font = |size, weight| create_font(face, (size * dpi + 48) / 96, weight);
            Self {
                body: font(13, FW_NORMAL),
                small: font(12, FW_NORMAL),
                action: font(16, FW_BOLD),
                titles: [22, 18, 15].map(|size| font(size, FW_BOLD)),
                dpi,
            }
        }
    }

    pub fn scale(&self, value: i32) -> i32 {
        (value * self.dpi + 48) / 96
    }

    pub fn unscale(&self, value: i32) -> i32 {
        value * 96 / self.dpi
    }

    pub fn rect(&self, (x, y, width, height): (i32, i32, i32, i32)) -> RECT {
        RECT {
            left: self.scale(x),
            top: self.scale(y),
            right: self.scale(x + width),
            bottom: self.scale(y + height),
        }
    }

    fn px(&self, value: f32) -> f32 {
        value * self.dpi as f32 / 96.0
    }

    /// Rounds the corners on Windows 11. Returns whether the system draws the coloured border.
    pub fn frame_window(&self, hwnd: HWND) -> bool {
        const DWMWCP_ROUND: u32 = 2;
        let set = |attribute: i32, value: u32| unsafe {
            DwmSetWindowAttribute(
                hwnd,
                attribute as u32,
                (&value as *const u32).cast(),
                size_of::<u32>() as u32,
            ) == 0
        };
        set(DWMWA_WINDOW_CORNER_PREFERENCE, DWMWCP_ROUND);
        set(DWMWA_BORDER_COLOR, colorref(FRAME));
        // Wine accepts these attributes and draws nothing, but it also reports no thickness.
        let mut thickness = 0u32;
        unsafe {
            DwmGetWindowAttribute(
                hwnd,
                DWMWA_VISIBLE_FRAME_BORDER_THICKNESS as u32,
                (&mut thickness as *mut u32).cast(),
                size_of::<u32>() as u32,
            );
        }
        thickness > 0
    }

    pub fn text_height(&self, hdc: HDC, font: HFONT, text: &str, width: i32) -> i32 {
        let mut rect = RECT {
            right: width,
            ..unsafe { zeroed() }
        };
        let flags = DT_CALCRECT | DT_WORDBREAK | DT_NOPREFIX | DT_EDITCONTROL;
        draw_text(hdc, font, 0, &mut rect, text, flags);
        rect.bottom
    }

    pub fn text_width(&self, hdc: HDC, font: HFONT, text: &str) -> i32 {
        let mut rect = unsafe { zeroed() };
        let flags = DT_CALCRECT | DT_SINGLELINE | DT_NOPREFIX;
        draw_text(hdc, font, 0, &mut rect, text, flags);
        rect.right
    }

    /// Draws the frames around the borderless edits, which their parent owns.
    pub fn paint_fields(&self, parent: HWND, hdc: HDC) {
        let canvas = Canvas::new(hdc);
        let focused = unsafe { GetFocus() };
        for child in children(parent) {
            let look = Look::of(child);
            if !look.is_field()
                || unsafe { GetWindowLongW(child, GWL_STYLE) } as u32 & WS_VISIBLE == 0
            {
                continue;
            }
            let line = match look {
                Look::FieldBad => RED,
                _ if child == focused => FOCUS,
                _ => FIELD_LINE,
            };
            canvas.round(self.field_frame(parent, child), self.px(4.0), WELL, line);
        }
    }

    pub fn field_frame(&self, parent: HWND, edit: HWND) -> RECT {
        let mut frame = child_rect(parent, edit);
        frame.left -= self.scale(11);
        frame.right += self.scale(11);
        frame.top -= self.scale(8);
        frame.bottom = frame.top + self.scale(36);
        frame
    }

    /// `NM_CUSTOMDRAW` of a button.
    pub fn draw_button(&self, notification: &NMCUSTOMDRAW) -> LRESULT {
        let hwnd = notification.hdr.hwndFrom;
        let state = unsafe { SendMessageW(hwnd, BM_GETSTATE, 0, 0) } as u32;
        let enabled = unsafe { IsWindowEnabled(hwnd) } != 0;
        let button = Button {
            text: window_text(hwnd),
            enabled,
            checked: state & BST_CHECKED != 0,
            pressed: enabled && state & BST_PUSHED != 0,
            focused: state & BST_FOCUS != 0,
            hot: enabled && state & BST_HOT != 0,
        };
        let rect = client_rect(hwnd);
        buffered(notification.hdc, rect, |hdc| {
            self.paint_button(hdc, rect, Look::of(hwnd), &button)
        });
        CDRF_SKIPDEFAULT as LRESULT
    }

    fn paint_button(&self, hdc: HDC, rect: RECT, look: Look, b: &Button) {
        let backdrop = if look == Look::LinkOnRail { WELL } else { PANE };
        fill(hdc, rect, backdrop);
        let radius = self.px(4.0);
        let center = DT_CENTER | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX;

        match look {
            Look::Gold | Look::GoldSmall => {
                // The large button reserves the space for its focus ring.
                let (face, font) = if look == Look::Gold {
                    (inset(rect, self.scale(4)), self.action)
                } else {
                    (rect, self.body)
                };
                let (top, bottom, text) = match b {
                    b if !b.enabled => (0x2A2620, 0x2A2620, 0x8C8271),
                    b if b.pressed => (0xD8962C, 0xC98822, ON_GOLD),
                    b if b.hot => (0xFFD982, 0xE3A23A, ON_GOLD),
                    _ => (0xF6CB6C, 0xD8962C, ON_GOLD),
                };
                let canvas = Canvas::new(hdc);
                if b.focused && look == Look::Gold {
                    canvas.outline(
                        inset(rect, self.scale(1)),
                        self.px(7.0),
                        FOCUS_BRIGHT,
                        self.px(2.0),
                    );
                }
                canvas.round_gradient(face, radius, top, bottom);
                if b.focused && look == Look::GoldSmall {
                    canvas.outline(face, radius, FOCUS_BRIGHT, self.px(2.0));
                }
                drop(canvas);
                draw_text(hdc, font, text, &mut { face }, &b.text, center);
            }
            Look::Check => {
                let size = self.scale(16);
                let top = (rect.bottom - size) / 2;
                let mark = RECT {
                    left: 0,
                    top,
                    right: size,
                    bottom: top + size,
                };
                let (face, line) = match b {
                    b if b.checked && b.enabled => (FOCUS, FOCUS),
                    b if b.checked => (0x6B5527, 0x6B5527),
                    b if b.hot => (WELL, BRONZE),
                    _ => (WELL, 0x6D6A65),
                };
                let canvas = Canvas::new(hdc);
                canvas.round(mark, self.px(3.0), face, line);
                if b.checked {
                    let at = |x: f32, y: f32| (self.px(x), top as f32 + self.px(y));
                    let tick = [at(3.8, 8.2), at(6.8, 11.2), at(12.2, 5.0)];
                    canvas.lines(&tick, ON_GOLD, self.px(2.0));
                }
                if b.focused {
                    canvas.outline(mark, self.px(3.0), FOCUS_BRIGHT, self.px(2.0));
                }
                drop(canvas);
                let color = if b.enabled { TEXT } else { DISABLED };
                let mut area = RECT {
                    left: self.scale(24),
                    ..rect
                };
                let flags = DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX;
                draw_text(hdc, self.body, color, &mut area, &b.text, flags);
            }
            Look::Minimize | Look::Close => {
                let color = match (b.hot, look) {
                    (true, Look::Close) => {
                        fill(hdc, rect, 0xB23A3F);
                        0xFFFFFF
                    }
                    (true, _) => {
                        fill(hdc, rect, LINE);
                        TEXT
                    }
                    _ => 0xAEA89E,
                };
                let (cx, cy) = (rect.right as f32 / 2.0, rect.bottom as f32 / 2.0);
                let r = self.px(5.0);
                let canvas = Canvas::new(hdc);
                if look == Look::Close {
                    canvas.lines(&[(cx - r, cy - r), (cx + r, cy + r)], color, self.px(1.0));
                    canvas.lines(&[(cx + r, cy - r), (cx - r, cy + r)], color, self.px(1.0));
                } else {
                    canvas.lines(&[(cx - r, cy), (cx + r, cy)], color, self.px(1.0));
                }
            }
            look if look.is_link() => {
                let color = match look {
                    _ if !b.enabled => DISABLED,
                    _ if b.hot || b.focused => FOCUS_BRIGHT,
                    Look::Link => 0xAEA89E,
                    _ => GOLD,
                };
                if b.focused {
                    Canvas::new(hdc).outline(rect, self.px(3.0), FRAME, self.px(1.0));
                }
                draw_text(hdc, self.body, color, &mut { rect }, &b.text, center);
            }
            _ => {
                let (face, line, text) = match b {
                    b if !b.enabled => (0x13151C, 0x24262E, DISABLED),
                    b if b.pressed => (WELL, BRONZE, TEXT),
                    b if b.focused => (0x171A23, FOCUS, TEXT),
                    b if b.hot => (0x1D212C, 0x735A35, TEXT),
                    _ => (0x171A23, 0x3A3D48, 0xD5CFC3),
                };
                Canvas::new(hdc).round(rect, radius, face, line);
                draw_text(hdc, self.body, text, &mut { rect }, &b.text, center);
            }
        }
    }

    /// `WM_DRAWITEM`: messages, the status line and the rows of an open list.
    pub fn draw_item(&self, item: &DRAWITEMSTRUCT) {
        if item.CtlType == ODT_COMBOBOX {
            if item.itemState & ODS_COMBOBOXEDIT != 0 {
                unsafe { InvalidateRect(item.hwndItem, null(), 0) };
                return;
            }
            let selected = item.itemState & ODS_SELECTED != 0;
            fill(
                item.hDC,
                item.rcItem,
                if selected { 0x3A2F1C } else { WELL },
            );
            if item.itemID == u32::MAX {
                return;
            }
            let mut area = item.rcItem;
            area.left += self.scale(11);
            let flags = DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX | DT_END_ELLIPSIS;
            let text = combo_text(item.hwndItem, item.itemID as usize);
            let color = if selected { FOCUS_BRIGHT } else { TEXT };
            draw_text(item.hDC, self.body, color, &mut area, &text, flags);
            return;
        }
        let rect = item.rcItem;
        let look = Look::of(item.hwndItem);
        let text = window_text(item.hwndItem);
        buffered(item.hDC, rect, |hdc| {
            self.paint_message(hdc, rect, look, &text)
        });
    }

    fn paint_message(&self, hdc: HDC, rect: RECT, look: Look, text: &str) {
        if look == Look::Status {
            fill(hdc, rect, WELL);
            let flags = DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX | DT_END_ELLIPSIS;
            return draw_text(hdc, self.small, TEXT_SOFT, &mut { rect }, text, flags);
        }
        if look == Look::RailNote {
            fill(hdc, rect, WELL);
            let flags = DT_RIGHT | DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX | DT_END_ELLIPSIS;
            return draw_text(hdc, self.small, TEXT_DIM, &mut { rect }, text, flags);
        }
        let (back, color) = match look {
            Look::Error => (0x2A171B, 0xF2A0A2),
            Look::Warning => (PANE, 0xE8B87A),
            Look::Success => (PANE, GREEN),
            _ => (PANE, TEXT_DIM),
        };
        fill(hdc, rect, back);
        let mut area = rect;
        if look == Look::Error {
            let bar = RECT {
                right: rect.left + self.scale(3),
                ..rect
            };
            fill(hdc, bar, RED);
            area = self.message_area(look, rect);
        }
        let height = self.text_height(hdc, self.small, text, area.right - area.left);
        area.top += ((rect.bottom - rect.top - height) / 2).max(0);
        let flags = DT_WORDBREAK | DT_NOPREFIX | DT_EDITCONTROL | DT_END_ELLIPSIS;
        draw_text(hdc, self.small, color, &mut area, text, flags);
    }

    fn message_area(&self, look: Look, rect: RECT) -> RECT {
        let pad = if look == Look::Error {
            self.scale(11)
        } else {
            0
        };
        RECT {
            left: rect.left + pad,
            right: rect.right - pad,
            ..rect
        }
    }

    pub fn message_fits(&self, hwnd: HWND, look: Look, text: &str) -> bool {
        let area = self.message_area(look, client_rect(hwnd));
        with_dc(hwnd, |hdc| {
            self.text_height(hdc, self.small, text, area.right - area.left) <= area.bottom
        })
    }

    pub fn paint_combo(&self, hwnd: HWND, hdc: HDC) {
        let rect = client_rect(hwnd);
        let enabled = unsafe { IsWindowEnabled(hwnd) } != 0;
        let focused = unsafe { GetFocus() } == hwnd;
        buffered(hdc, rect, |hdc| {
            fill(hdc, rect, PANE);
            let canvas = Canvas::new(hdc);
            let line = if focused { FOCUS } else { FIELD_LINE };
            canvas.round(rect, self.px(4.0), WELL, line);
            let (x, y) = (rect.right as f32 - self.px(18.0), rect.bottom as f32 / 2.0);
            let r = self.px(4.0);
            let arrow = [(x - r, y - r / 2.0), (x, y + r / 2.0), (x + r, y - r / 2.0)];
            canvas.lines(&arrow, 0xAEA89E, self.px(1.4));
            drop(canvas);

            let selected = unsafe { SendMessageW(hwnd, CB_GETCURSEL, 0, 0) };
            if let Ok(index) = usize::try_from(selected) {
                let mut area = rect;
                area.left += self.scale(11);
                area.right -= self.scale(30);
                let color = if enabled { TEXT } else { DISABLED };
                let flags = DT_VCENTER | DT_SINGLELINE | DT_NOPREFIX | DT_END_ELLIPSIS;
                draw_text(
                    hdc,
                    self.body,
                    color,
                    &mut area,
                    &combo_text(hwnd, index),
                    flags,
                );
            }
        });
    }

    /// Text and background of edits, labels and lists: the result of a `WM_CTLCOLOR*` message.
    pub fn control_colors(&self, hdc: HDC, control: HWND, list: bool) -> LRESULT {
        let (back, text) = match Look::of(control) {
            _ if list => (WELL, TEXT),
            Look::Field | Look::FieldBad => (WELL, TEXT),
            Look::News => (NEWS, 0xD5CFC3),
            _ => (PANE, 0xAEA89E),
        };
        unsafe {
            SetBkColor(hdc, colorref(back));
            SetTextColor(hdc, colorref(text));
            SetDCBrushColor(hdc, colorref(back));
            GetStockObject(DC_BRUSH) as LRESULT
        }
    }

    pub fn paint_logo(&self, hdc: HDC, x: i32, y: i32, size: i32) {
        let canvas = Canvas::new(hdc);
        let unit = self.px(size as f32) / 32.0;
        let (left, top) = (self.px(x as f32), self.px(y as f32));
        let at = |(x, y): (f32, f32)| (left + x * unit, top + y * unit);
        // The path of web/src/favicon.svg.
        let arch = Path::new();
        arch.line(at((4.0, 28.0)), at((4.0, 15.0)));
        arch.curve([(4.0, 15.0), (4.0, 8.4), (9.4, 4.0), (16.0, 4.0)].map(at));
        arch.curve([(16.0, 4.0), (22.6, 4.0), (28.0, 8.4), (28.0, 15.0)].map(at));
        arch.line(at((28.0, 28.0)), at((22.0, 28.0)));
        arch.line(at((22.0, 28.0)), at((22.0, 16.0)));
        arch.curve([(22.0, 16.0), (22.0, 12.5), (19.5, 10.0), (16.0, 10.0)].map(at));
        arch.curve([(16.0, 10.0), (12.5, 10.0), (10.0, 12.5), (10.0, 16.0)].map(at));
        arch.line(at((10.0, 16.0)), at((10.0, 28.0)));
        canvas.fill_path(&arch, 0xF0B84C);
        let gem = Path::new();
        let points = [(16.0, 15.0), (19.0, 20.0), (16.0, 28.0), (13.0, 20.0)].map(at);
        for (i, &point) in points.iter().enumerate() {
            gem.line(point, points[(i + 1) % points.len()]);
        }
        canvas.fill_path(&gem, 0x8D97C4);
    }

    /// The picture with its shading, or the built-in one if `custom` cannot be decoded.
    pub fn stage(&self, custom: Option<&[u8]>) -> Bitmap {
        let size = (self.scale(STAGE.0), self.scale(STAGE.1));
        with_dc(null_mut(), |screen| {
            let bitmap = Bitmap(unsafe { CreateCompatibleBitmap(screen, size.0, size.1) });
            on_bitmap(screen, bitmap.0, |hdc| {
                let area = RECT {
                    left: 0,
                    top: 0,
                    right: size.0,
                    bottom: size.1,
                };
                fill(hdc, area, PANE);
                let canvas = Canvas::new(hdc);
                if !custom.is_some_and(|data| canvas.cover(data, size)) {
                    canvas.cover(BUILT_IN_BACKGROUND, size);
                }
                let (width, height) = (size.0 as f32, size.1 as f32);
                let (top, bottom) = (self.px(132.0), self.px(90.0));
                let side = width * 0.22;
                // Whatever the picture, the server name has to stay readable and the right edge
                // has to blend into the login area.
                canvas.shade(
                    (0.0, 0.0, width, top),
                    (0xDB, 0x08090D),
                    (0, 0x08090D),
                    true,
                );
                let area = (0.0, height - bottom, width, bottom);
                canvas.shade(area, (0, 0x08090D), (0xB3, 0x08090D), true);
                let area = (width - side, 0.0, side, height);
                canvas.shade(area, (0, PANE), (0xFF, PANE), false);
            });
            bitmap
        })
    }
}

struct Button {
    text: String,
    enabled: bool,
    checked: bool,
    pressed: bool,
    focused: bool,
    hot: bool,
}

pub struct Bitmap(HBITMAP);

impl Bitmap {
    pub fn draw(&self, hdc: HDC) {
        unsafe {
            let mut info: BITMAP = zeroed();
            GetObjectW(
                self.0,
                size_of::<BITMAP>() as i32,
                (&mut info as *mut BITMAP).cast(),
            );
            let source = CreateCompatibleDC(hdc);
            let previous = SelectObject(source, self.0);
            BitBlt(
                hdc,
                0,
                0,
                info.bmWidth,
                info.bmHeight,
                source,
                0,
                0,
                SRCCOPY,
            );
            SelectObject(source, previous);
            DeleteDC(source);
        }
    }
}

impl Drop for Bitmap {
    fn drop(&mut self) {
        unsafe { DeleteObject(self.0) };
    }
}

fn on_bitmap(like: HDC, bitmap: HBITMAP, draw: impl FnOnce(HDC)) {
    unsafe {
        let hdc = CreateCompatibleDC(like);
        let previous = SelectObject(hdc, bitmap);
        draw(hdc);
        SelectObject(hdc, previous);
        DeleteDC(hdc);
    }
}

/// Draws off-screen first to avoid flicker. `rect` must start at the origin.
pub fn buffered(target: HDC, rect: RECT, draw: impl FnOnce(HDC)) {
    let (width, height) = (rect.right, rect.bottom);
    let bitmap = Bitmap(unsafe { CreateCompatibleBitmap(target, width.max(1), height.max(1)) });
    on_bitmap(target, bitmap.0, |hdc| {
        draw(hdc);
        unsafe { BitBlt(target, 0, 0, width, height, hdc, 0, 0, SRCCOPY) };
    });
}

/// GDI+ drawing on a device context. Text goes through GDI once the canvas is dropped.
pub struct Canvas(*mut GpGraphics);

impl Canvas {
    pub fn new(hdc: HDC) -> Self {
        let mut graphics = null_mut();
        unsafe {
            GdipCreateFromHDC(hdc, &mut graphics);
            GdipSetSmoothingMode(graphics, SmoothingModeAntiAlias);
            GdipSetPixelOffsetMode(graphics, PixelOffsetModeHalf);
            GdipSetInterpolationMode(graphics, InterpolationModeHighQualityBicubic);
        }
        Self(graphics)
    }

    fn solid(&self, color: Color, draw: impl FnOnce(*mut GpBrush)) {
        unsafe {
            let mut brush = null_mut();
            GdipCreateSolidFill(argb(0xFF, color), &mut brush);
            draw(brush.cast());
            GdipDeleteBrush(brush.cast());
        }
    }

    fn pen(&self, color: Color, width: f32, draw: impl FnOnce(*mut GpPen)) {
        unsafe {
            let mut pen = null_mut();
            GdipCreatePen1(argb(0xFF, color), width, UnitPixel, &mut pen);
            draw(pen);
            GdipDeletePen(pen);
        }
    }

    fn gradient(
        &self,
        (x, y, width, height): (f32, f32, f32, f32),
        from: u32,
        to: u32,
        vertical: bool,
        draw: impl FnOnce(*mut GpBrush),
    ) {
        // Slightly larger than the area, as GDI+ repeats the gradient at its very edge.
        let rect = RectF {
            X: x - 0.5,
            Y: y - 0.5,
            Width: width + 1.0,
            Height: height + 1.0,
        };
        let mode = if vertical {
            LinearGradientModeVertical
        } else {
            LinearGradientModeHorizontal
        };
        unsafe {
            let mut brush = null_mut();
            GdipCreateLineBrushFromRect(&rect, from, to, mode, WrapModeTileFlipXY, &mut brush);
            draw(brush.cast());
            GdipDeleteBrush(brush.cast());
        }
    }

    fn fill_path(&self, path: &Path, color: Color) {
        self.solid(color, |brush| unsafe {
            GdipFillPath(self.0, brush, path.0);
        });
    }

    pub fn round(&self, rect: RECT, radius: f32, face: Color, line: Color) {
        self.fill_path(&Path::round(rect, 0.0, radius), face);
        self.outline(rect, radius, line, 1.0);
    }

    fn outline(&self, rect: RECT, radius: f32, color: Color, width: f32) {
        let path = Path::round(rect, width / 2.0, radius);
        self.pen(color, width, |pen| unsafe {
            GdipDrawPath(self.0, pen, path.0);
        });
    }

    fn round_gradient(&self, rect: RECT, radius: f32, top: Color, bottom: Color) {
        let path = Path::round(rect, 0.0, radius);
        let area = (
            rect.left as f32,
            rect.top as f32,
            (rect.right - rect.left) as f32,
            (rect.bottom - rect.top) as f32,
        );
        self.gradient(
            area,
            argb(0xFF, top),
            argb(0xFF, bottom),
            true,
            |brush| unsafe {
                GdipFillPath(self.0, brush, path.0);
            },
        );
    }

    fn shade(
        &self,
        area: (f32, f32, f32, f32),
        from: (u8, Color),
        to: (u8, Color),
        vertical: bool,
    ) {
        let (x, y, width, height) = area;
        self.gradient(
            area,
            argb(from.0, from.1),
            argb(to.0, to.1),
            vertical,
            |brush| unsafe {
                GdipFillRectangle(self.0, brush, x, y, width, height);
            },
        );
    }

    fn lines(&self, points: &[(f32, f32)], color: Color, width: f32) {
        self.pen(color, width, |pen| {
            for pair in points.windows(2) {
                let ((x1, y1), (x2, y2)) = (pair[0], pair[1]);
                unsafe { GdipDrawLine(self.0, pen, x1, y1, x2, y2) };
            }
        });
    }

    pub fn dot(&self, rect: RECT, color: Color) {
        let (x, y) = (rect.left as f32, rect.top as f32);
        let size = (rect.right - rect.left) as f32;
        self.solid(color, |brush| unsafe {
            GdipFillEllipse(self.0, brush, x, y, size, size);
        });
    }

    /// Scales the picture to cover `size` and crops what is left over evenly.
    fn cover(&self, data: &[u8], size: (i32, i32)) -> bool {
        let Ok(len) = u32::try_from(data.len()) else {
            return false;
        };
        unsafe {
            let stream = SHCreateMemStream(data.as_ptr(), len);
            if stream.is_null() {
                return false;
            }
            let mut bitmap = null_mut();
            let mut drawn = false;
            if GdipCreateBitmapFromStream(stream, &mut bitmap) == 0 {
                let image: *mut GpImage = bitmap.cast();
                let (mut width, mut height) = (0, 0);
                GdipGetImageWidth(image, &mut width);
                GdipGetImageHeight(image, &mut height);
                if width > 0 && height > 0 {
                    let (width, height) = (width as f32, height as f32);
                    let (dst_width, dst_height) = (size.0 as f32, size.1 as f32);
                    let scale = (dst_width / width).max(dst_height / height);
                    let (src_width, src_height) = (dst_width / scale, dst_height / scale);
                    drawn = GdipDrawImageRectRect(
                        self.0,
                        image,
                        0.0,
                        0.0,
                        dst_width,
                        dst_height,
                        (width - src_width) / 2.0,
                        (height - src_height) / 2.0,
                        src_width,
                        src_height,
                        UnitPixel,
                        null(),
                        0,
                        null_mut(),
                    ) == 0;
                }
                GdipDisposeImage(image);
            }
            release(stream);
            drawn
        }
    }
}

impl Drop for Canvas {
    fn drop(&mut self) {
        unsafe { GdipDeleteGraphics(self.0) };
    }
}

/// # Safety
/// `object` must be a COM interface pointer that is not used afterwards.
unsafe fn release(object: *mut core::ffi::c_void) {
    type Release = unsafe extern "system" fn(*mut core::ffi::c_void) -> u32;
    // IUnknown: QueryInterface, AddRef, Release.
    let table = *(object as *const *const Release);
    (*table.add(2))(object);
}

struct Path(*mut GpPath);

impl Path {
    fn new() -> Self {
        let mut path = null_mut();
        unsafe { GdipCreatePath(FillModeAlternate, &mut path) };
        Self(path)
    }

    fn round(rect: RECT, shrink: f32, radius: f32) -> Self {
        let (left, top) = (rect.left as f32 + shrink, rect.top as f32 + shrink);
        let (right, bottom) = (rect.right as f32 - shrink, rect.bottom as f32 - shrink);
        let size = (radius - shrink).max(0.5) * 2.0;
        let path = Self::new();
        for (x, y, start) in [
            (left, top, 180.0),
            (right - size, top, 270.0),
            (right - size, bottom - size, 0.0),
            (left, bottom - size, 90.0),
        ] {
            unsafe { GdipAddPathArc(path.0, x, y, size, size, start, 90.0) };
        }
        unsafe { GdipClosePathFigure(path.0) };
        path
    }

    fn line(&self, from: (f32, f32), to: (f32, f32)) {
        unsafe { GdipAddPathLine(self.0, from.0, from.1, to.0, to.1) };
    }

    fn curve(&self, [a, b, c, d]: [(f32, f32); 4]) {
        unsafe { GdipAddPathBezier(self.0, a.0, a.1, b.0, b.1, c.0, c.1, d.0, d.1) };
    }
}

impl Drop for Path {
    fn drop(&mut self) {
        unsafe { GdipDeletePath(self.0) };
    }
}

fn argb(alpha: u8, color: Color) -> u32 {
    u32::from(alpha) << 24 | color
}

fn colorref(color: Color) -> u32 {
    (color & 0xFF) << 16 | color & 0xFF00 | color >> 16
}

pub fn fill(hdc: HDC, rect: RECT, color: Color) {
    unsafe {
        SetDCBrushColor(hdc, colorref(color));
        FillRect(hdc, &rect, GetStockObject(DC_BRUSH));
    }
}

pub fn draw_text(hdc: HDC, font: HFONT, color: Color, rect: &mut RECT, text: &str, flags: u32) {
    let text = wide(text);
    unsafe {
        let previous = SelectObject(hdc, font);
        SetBkMode(hdc, TRANSPARENT as i32);
        SetTextColor(hdc, colorref(color));
        DrawTextW(hdc, text.as_ptr(), -1, rect, flags);
        SelectObject(hdc, previous);
    }
}

pub fn with_dc<T>(hwnd: HWND, f: impl FnOnce(HDC) -> T) -> T {
    unsafe {
        let hdc = GetDC(hwnd);
        let result = f(hdc);
        ReleaseDC(hwnd, hdc);
        result
    }
}

pub fn inset(rect: RECT, by: i32) -> RECT {
    RECT {
        left: rect.left + by,
        top: rect.top + by,
        right: rect.right - by,
        bottom: rect.bottom - by,
    }
}

pub fn contains(rect: RECT, x: i32, y: i32) -> bool {
    (rect.left..rect.right).contains(&x) && (rect.top..rect.bottom).contains(&y)
}

pub fn client_rect(hwnd: HWND) -> RECT {
    unsafe {
        let mut rect = zeroed();
        GetClientRect(hwnd, &mut rect);
        rect
    }
}

pub fn child_rect(parent: HWND, child: HWND) -> RECT {
    unsafe {
        let mut rect: RECT = zeroed();
        GetWindowRect(child, &mut rect);
        MapWindowPoints(
            null_mut(),
            parent,
            (&mut rect as *mut RECT).cast::<POINT>(),
            2,
        );
        rect
    }
}

pub fn children(parent: HWND) -> impl Iterator<Item = HWND> {
    let first = unsafe { GetWindow(parent, GW_CHILD) };
    std::iter::successors(Some(first), |&hwnd| {
        Some(unsafe { GetWindow(hwnd, GW_HWNDNEXT) })
    })
    .take_while(|hwnd| !hwnd.is_null())
}

pub fn window_text(hwnd: HWND) -> String {
    unsafe {
        let mut buffer = vec![0u16; GetWindowTextLengthW(hwnd) as usize + 1];
        let len = GetWindowTextW(hwnd, buffer.as_mut_ptr(), buffer.len() as i32);
        String::from_utf16_lossy(&buffer[..len as usize])
    }
}

fn combo_text(hwnd: HWND, index: usize) -> String {
    unsafe {
        let len = SendMessageW(hwnd, CB_GETLBTEXTLEN, index, 0);
        let Ok(len) = usize::try_from(len) else {
            return String::new();
        };
        let mut buffer = vec![0u16; len + 1];
        SendMessageW(hwnd, CB_GETLBTEXT, index, buffer.as_mut_ptr() as LPARAM);
        String::from_utf16_lossy(&buffer[..len])
    }
}

/// Subclass procedure of the drop-down lists: Windows has no custom drawing for their closed part.
/// `data` points to the skin, which outlives every window.
pub unsafe extern "system" fn combo_proc(
    hwnd: HWND,
    msg: u32,
    wparam: WPARAM,
    lparam: LPARAM,
    _id: usize,
    data: usize,
) -> LRESULT {
    match msg {
        WM_ERASEBKGND => 1,
        WM_PAINT => {
            let mut paint = zeroed();
            let hdc = BeginPaint(hwnd, &mut paint);
            (*(data as *const Skin)).paint_combo(hwnd, hdc);
            EndPaint(hwnd, &paint);
            0
        }
        _ => {
            let result = DefSubclassProc(hwnd, msg, wparam, lparam);
            if matches!(msg, WM_SETFOCUS | WM_KILLFOCUS | WM_ENABLE | CB_SETCURSEL) {
                InvalidateRect(hwnd, null(), 0);
            }
            result
        }
    }
}

unsafe fn pick_font_face(screen: HDC) -> &'static str {
    const PREFERRED: &str = "Microsoft YaHei UI";
    let font = create_font(PREFERRED, 12, FW_NORMAL);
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

unsafe fn create_font(face: &str, pixels: i32, weight: u32) -> HFONT {
    CreateFontW(
        -pixels,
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
