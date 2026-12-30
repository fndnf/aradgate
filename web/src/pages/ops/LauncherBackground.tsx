import { useCallback, useEffect, useRef, useState, type DragEvent, type KeyboardEvent, type PointerEvent } from "react";
import * as api from "../../api/client";
import type { LauncherConfig } from "../../api/types";
import builtIn from "../../assets/launcher-background.jpg";
import { ConfirmModal } from "../../components/ConfirmModal";
import { Button, Field, LoadError, Loading, Notice, Panel, Pill } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import type { AsyncState } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";

// Twice the size at which the launcher shows the picture, for high-DPI screens.
const WIDTH = 1040;
const HEIGHT = 968;
const MAX_ZOOM = 3;

interface Draft {
  image: ImageBitmap;
  zoom: number;
  // Which part is kept: 0 for the left or top edge, 1 for the right or bottom edge.
  x: number;
  y: number;
}

const clamp = (value: number) => Math.min(1, Math.max(0, value));

// How far the scaled picture extends beyond the frame.
function overflow({ image, zoom }: Draft): { x: number; y: number; scale: number } {
  const scale = Math.max(WIDTH / image.width, HEIGHT / image.height) * zoom;
  return { x: image.width * scale - WIDTH, y: image.height * scale - HEIGHT, scale };
}

function draw(canvas: HTMLCanvasElement, draft: Draft) {
  const ctx = canvas.getContext("2d");
  if (!ctx) return;
  const { x, y, scale } = overflow(draft);
  ctx.fillStyle = "#0f1118";
  ctx.fillRect(0, 0, WIDTH, HEIGHT);
  ctx.imageSmoothingQuality = "high";
  ctx.drawImage(draft.image, -x * draft.x, -y * draft.y, draft.image.width * scale, draft.image.height * scale);
}

function toJpeg(canvas: HTMLCanvasElement): Promise<Blob> {
  return new Promise((resolve, reject) => {
    canvas.toBlob((blob) => (blob ? resolve(blob) : reject(new Error("浏览器无法导出这张图片。"))), "image/jpeg", 0.88);
  });
}

export function LauncherBackground({ config, background }: { config: LauncherConfig; background: AsyncState<string> }) {
  const notify = useToast();
  const [draft, setDraft] = useState<Draft | null>(null);
  const [busy, setBusy] = useState(false);
  const [over, setOver] = useState(false);
  const [resetting, setResetting] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const picker = useRef<HTMLInputElement>(null);
  const dragged = useRef<{ x: number; y: number } | null>(null);
  const sha256 = background.data;

  useEffect(() => {
    if (draft && canvas.current) draw(canvas.current, draft);
  }, [draft]);

  const image = draft?.image;
  useEffect(() => () => image?.close(), [image]);

  const choose = async (file: File | undefined) => {
    if (!file || busy) return;
    setError(null);
    try {
      setDraft({ image: await createImageBitmap(file), zoom: 1, x: 0.5, y: 0.5 });
    } catch {
      setError("无法读取这个文件，请选择 JPG、PNG 或 WebP 图片。");
    }
  };

  const move = useCallback((dx: number, dy: number) => {
    setDraft((d) => {
      if (!d) return d;
      const room = overflow(d);
      // Below half a pixel there is nothing to move, only rounding noise to divide by.
      const shift = (at: number, by: number, space: number) => (space > 0.5 ? clamp(at - by / space) : at);
      return { ...d, x: shift(d.x, dx, room.x), y: shift(d.y, dy, room.y) };
    });
  }, []);

  const onPointerDown = (e: PointerEvent<HTMLCanvasElement>) => {
    if (busy) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    dragged.current = { x: e.clientX, y: e.clientY };
  };
  const onPointerMove = (e: PointerEvent<HTMLCanvasElement>) => {
    const from = dragged.current;
    if (!from) return;
    const ratio = WIDTH / e.currentTarget.clientWidth;
    move((e.clientX - from.x) * ratio, (e.clientY - from.y) * ratio);
    dragged.current = { x: e.clientX, y: e.clientY };
  };
  const onKeyDown = (e: KeyboardEvent<HTMLCanvasElement>) => {
    const step = { ArrowLeft: [-24, 0], ArrowRight: [24, 0], ArrowUp: [0, -24], ArrowDown: [0, 24] }[e.key];
    if (!step || busy) return;
    e.preventDefault();
    move(step[0], step[1]);
  };

  const apply = async () => {
    if (!canvas.current) return;
    setBusy(true);
    setError(null);
    try {
      await api.setLauncherBackground(await toJpeg(canvas.current));
      setDraft(null);
      notify("ok", "登录器背景已更换，玩家下次打开登录器时生效");
      background.reload();
    } catch (err) {
      setError(errorMessage(err));
    }
    setBusy(false);
  };

  const onDrop = (e: DragEvent) => {
    e.preventDefault();
    setOver(false);
    void choose(e.dataTransfer.files[0]);
  };

  const small = draft && (draft.image.width < WIDTH / 2 || draft.image.height < HEIGHT / 2);

  return (
    <Panel
      title="登录器背景"
      description="换成你自己的图。已经发出去的登录器会在下次打开时自动换上，不用重新打包。"
      actions={
        draft ? (
          <Pill tone="warn">预览中，还没有应用</Pill>
        ) : (
          sha256 !== undefined && <Pill tone={sha256 ? "ok" : "neutral"}>{sha256 ? "自定义" : "内置背景"}</Pill>
        )
      }
    >
      {sha256 === undefined ? (
        background.error ? (
          <LoadError message={background.error} onRetry={background.reload} />
        ) : (
          <Loading />
        )
      ) : (
        <div className="backdrop">
          <div
            className={over ? "backdrop-stage is-over" : "backdrop-stage"}
            onDragOver={(e) => {
              e.preventDefault();
              setOver(true);
            }}
            onDragLeave={() => setOver(false)}
            onDrop={onDrop}
          >
            {draft ? (
              <canvas
                ref={canvas}
                width={WIDTH}
                height={HEIGHT}
                tabIndex={0}
                role="img"
                aria-label="背景预览，拖动或按方向键调整位置"
                onPointerDown={onPointerDown}
                onPointerMove={onPointerMove}
                onPointerUp={() => (dragged.current = null)}
                onPointerCancel={() => (dragged.current = null)}
                onKeyDown={onKeyDown}
              />
            ) : (
              <img src={sha256 ? api.launcherBackgroundUrl(sha256) : builtIn} alt="当前的登录器背景" />
            )}
            <div className="backdrop-shade" aria-hidden="true">
              <b>{config.server_name || "服务器名称"}</b>
              {config.announcement.trim() && (
                <div>
                  <small>服务器公告</small>
                  <p>{config.announcement}</p>
                </div>
              )}
            </div>
          </div>
          <div className="stack">
            {draft ? (
              <>
                <p className="field-hint">拖动左边的图片调整位置，键盘可以用方向键。</p>
                <Field label="缩放">
                  {(p) => (
                    <input
                      {...p}
                      type="range"
                      min={1}
                      max={MAX_ZOOM}
                      step={0.01}
                      value={draft.zoom}
                      disabled={busy}
                      onChange={(e) => setDraft({ ...draft, zoom: Number(e.target.value) })}
                    />
                  )}
                </Field>
                {small && (
                  <Notice tone="warn">
                    这张图只有 {draft.image.width}×{draft.image.height}，放大后会发糊。建议至少 {WIDTH}×{HEIGHT}。
                  </Notice>
                )}
              </>
            ) : (
              <p className="field-hint">
                选择或拖入一张 JPG、PNG 或 WebP，建议不小于 {WIDTH}×{HEIGHT}
                。主体放在中间偏上，下方会被公告挡住，右侧会渐变到登录区。
              </p>
            )}
            {error && <Notice>{error}</Notice>}
            <div className="actions">
              {draft && (
                <Button variant="primary" busy={busy} onClick={() => void apply()}>
                  应用背景
                </Button>
              )}
              <Button icon="upload" disabled={busy} onClick={() => picker.current?.click()}>
                {draft ? "换一张" : "选择图片"}
              </Button>
              {draft ? (
                <Button
                  variant="ghost"
                  disabled={busy}
                  onClick={() => {
                    setDraft(null);
                    setError(null);
                  }}
                >
                  取消
                </Button>
              ) : (
                sha256 && <Button onClick={() => setResetting(true)}>恢复内置背景</Button>
              )}
            </div>
            <input
              ref={picker}
              type="file"
              accept="image/*"
              hidden
              onChange={(e) => {
                void choose(e.target.files?.[0]);
                e.target.value = "";
              }}
            />
          </div>
        </div>
      )}
      {resetting && (
        <ConfirmModal
          title="恢复内置背景"
          confirmLabel="恢复内置背景"
          onClose={() => setResetting(false)}
          onConfirm={async () => {
            await api.resetLauncherBackground();
            notify("ok", "已恢复内置背景");
            background.reload();
          }}
        >
          <p>服务端保存的自定义背景会被删除，玩家下次打开登录器时换回内置背景。</p>
        </ConfirmModal>
      )}
    </Panel>
  );
}
