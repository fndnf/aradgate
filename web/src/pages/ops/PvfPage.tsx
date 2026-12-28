import { useEffect, useRef, useState, type DragEvent } from "react";
import { Link, useLocation } from "react-router-dom";
import * as api from "../../api/client";
import {
  PVF_PROTECTION_MODES,
  type DryRunPreview,
  type PvfProtection,
  type PvfProtectionMode,
  type PvfVersion,
} from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { Icon } from "../../components/Icon";
import {
  Button,
  Checkbox,
  Empty,
  Fact,
  Field,
  Hash,
  LoadError,
  Loading,
  Notice,
  PageHeader,
  Panel,
  Pill,
  Progress,
} from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatBytes, formatDuration, formatTime, toDate } from "../../lib/format";
import { PVF_PROTECTION_LABELS } from "../../lib/labels";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { useUpload } from "../../state/UploadContext";

type Pending = { kind: "deploy" | "rollback"; version: PvfVersion };

export function PvfPage() {
  const { completed } = useUpload();
  const { data, error, loading, reload } = useAsync(api.listPvfVersions, String(completed));
  const [pending, setPending] = useState<Pending | null>(null);

  const versions = data?.versions ?? [];
  const live = versions.find((v) => v.is_live);
  const liveTime = toDate(live?.created_at)?.getTime();
  const canRollback = (v: PvfVersion) => {
    const t = toDate(v.created_at)?.getTime();
    return liveTime === undefined || t === undefined || t < liveTime;
  };

  return (
    <>
      <PageHeader
        title="PVF 发布与回滚"
        description="上传只会归档为新版本，部署后才会替换游戏服务器上的 Script.pvf。"
        actions={
          <Button icon="refresh" onClick={reload} busy={loading && !!data}>
            刷新
          </Button>
        }
      />
      <UploadPanel />
      <Panel
        title="版本历史"
        actions={
          data?.live_sha256 && (
            <a className="btn btn-secondary btn-sm" href={api.downloadPvfUrl("live")} download="Script.pvf">
              <Icon name="download" size={16} />
              下载现网明文
            </a>
          )
        }
        flush
      >
        {error && (
          <div className="pad">
            <LoadError message={error} onRetry={reload} />
          </div>
        )}
        {!data && loading && <Loading />}
        {data && !live && data.live_sha256 && (
          <div className="pad">
            <Notice tone="info">
              现网 PVF（<Hash value={data.live_sha256} />）不在版本列表里。部署其他版本前，服务端会先把它备份归档。
            </Notice>
          </div>
        )}
        {data && versions.length === 0 && <Empty title="还没有归档版本">上传 Script.pvf 后会出现在这里。</Empty>}
        {versions.length > 0 && (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>版本</th>
                  <th>SHA-256</th>
                  <th className="num">大小</th>
                  <th>归档时间</th>
                  <th>
                    <span className="visually-hidden">操作</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                {versions.map((v) => (
                  <tr key={v.id} className={v.is_live ? "is-live" : undefined}>
                    <td>
                      <div className="cell-title">
                        <span>{v.note || "无备注"}</span>
                        {v.is_live && (
                          <Pill tone="gold" dot>
                            现网
                          </Pill>
                        )}
                      </div>
                      <small className="dim">{v.filename}</small>
                    </td>
                    <td>
                      <Hash value={v.sha256} />
                    </td>
                    <td className="num">{formatBytes(v.size)}</td>
                    <td className="nowrap">{formatTime(v.created_at)}</td>
                    <td>
                      <div className="row-actions">
                        <a className="btn btn-secondary btn-sm" href={api.downloadPvfUrl(v.id)} download>
                          下载明文
                        </a>
                        {!v.is_live && canRollback(v) && (
                          <Button size="sm" onClick={() => setPending({ kind: "rollback", version: v })}>
                            回滚
                          </Button>
                        )}
                        {!v.is_live && (
                          <Button size="sm" onClick={() => setPending({ kind: "deploy", version: v })}>
                            部署
                          </Button>
                        )}
                      </div>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        )}
      </Panel>
      {(data || error) && <ProtectionPanel liveSha256={data?.live_sha256 ?? ""} />}
      {pending && <PublishModal {...pending} live={live} onClose={() => setPending(null)} onDone={reload} />}
    </>
  );
}

function ProtectionPanel({ liveSha256 }: { liveSha256: string }) {
  const { data, error, reload } = useAsync(api.getPvfProtection, liveSha256);
  const { hash } = useLocation();
  const loaded = data !== undefined;
  useEffect(() => {
    if (hash === "#protection") document.getElementById("protection")?.scrollIntoView();
  }, [hash, loaded]);

  return (
    <div id="protection">
      <Panel
        title="客户端 PVF 保护（可选）"
        description="只影响玩家电脑上的 Script.pvf，服务端始终使用明文文件。"
        actions={
          data && (
            <Pill tone={data.mode === "none" ? "neutral" : "ok"} dot>
              当前：{PVF_PROTECTION_LABELS[data.mode].name}
            </Pill>
          )
        }
      >
        {error && <LoadError message={error} onRetry={reload} />}
        {!data && !error && <Loading />}
        {data && <ProtectionForm key={data.mode} status={data} onChanged={reload} />}
      </Panel>
    </div>
  );
}

function ProtectionForm({ status, onChanged }: { status: PvfProtection; onChanged: () => void }) {
  const notify = useToast();
  const [mode, setMode] = useState<PvfProtectionMode>(status.mode);
  const [confirming, setConfirming] = useState<"mode" | "rotate" | null>(null);
  const encrypted = status.mode === "encrypt";

  return (
    <div className="stack">
      <fieldset className="arch mode-options">
        <legend className="visually-hidden">保护模式</legend>
        {PVF_PROTECTION_MODES.map((m) => (
          <label key={m} className={mode === m ? "arch-option is-selected" : "arch-option"}>
            <input type="radio" name="pvf-protection" value={m} checked={mode === m} onChange={() => setMode(m)} />
            <span>
              <b>
                {PVF_PROTECTION_LABELS[m].name} <code className="dim">{m}</code>
              </b>
              <small>{PVF_PROTECTION_LABELS[m].detail}</small>
            </span>
          </label>
        ))}
      </fieldset>
      {mode !== status.mode && (
        <div className="actions">
          <Button variant="primary" onClick={() => setConfirming("mode")}>
            切换为{PVF_PROTECTION_LABELS[mode].name}
          </Button>
          <Button variant="ghost" onClick={() => setMode(status.mode)}>
            取消
          </Button>
        </div>
      )}
      <dl className="facts facts-wide">
        <Fact label={encrypted ? "明文 SHA-256（服务端）" : "现网 SHA-256"}>
          <Hash value={status.live_plain_sha256} length={64} />
        </Fact>
        {encrypted && (
          <Fact label="加密版 SHA-256（客户端）">
            {status.live_encrypted_sha256 ? (
              <Hash value={status.live_encrypted_sha256} length={64} />
            ) : (
              <span className="dim">尚未生成，下载加密版后可见</span>
            )}
          </Fact>
        )}
        {status.live_size_bytes !== undefined && <Fact label="文件大小">{formatBytes(status.live_size_bytes)}</Fact>}
        <Fact label="密钥指纹">
          {status.has_key ? (
            <Hash value={status.key_fingerprint} length={64} />
          ) : (
            <span className="dim">还没有密钥，首次启用透明加密时自动生成</span>
          )}
        </Fact>
      </dl>
      {(encrypted || status.has_key) && (
        <div className="actions">
          {encrypted && (
            <a className="btn btn-secondary btn-md" href={api.exportEncryptedPvfUrl()} download="Script.pvf">
              <Icon name="download" size={16} />
              下载加密版 Script.pvf
            </a>
          )}
          <Button variant="danger" onClick={() => setConfirming("rotate")}>
            轮换加密密钥
          </Button>
        </div>
      )}
      {confirming === "mode" && (
        <ConfirmModal
          title={`切换为${PVF_PROTECTION_LABELS[mode].name}`}
          confirmLabel="切换"
          tone="primary"
          onClose={() => setConfirming(null)}
          onConfirm={async () => {
            await api.setPvfProtection(mode);
            notify("ok", `PVF 保护已切换为${PVF_PROTECTION_LABELS[mode].name}`, {
              to: "/ops/launcher",
              label: "重新生成登录器",
            });
            onChanged();
          }}
        >
          <p>{PVF_PROTECTION_LABELS[mode].detail}</p>
          <ul className="bullets">
            {mode === "encrypt" && !status.has_key && <li>会自动生成一把加密密钥，只保存在服务端。</li>}
            {mode === "encrypt" && <li>切换后请下载加密版 Script.pvf 分发给玩家，或通过热更新下发。</li>}
            {mode === "verify" && <li>本地 Script.pvf 与现网版本不一致的玩家将无法启动游戏，请先确认玩家都已更新。</li>}
            {encrypted && <li>玩家手上的加密版 Script.pvf 需要换回明文版，否则客户端无法读取。</li>}
            <li>
              请到<Link to="/ops/launcher">登录器与密钥</Link>重新生成登录器并分发，让玩家端使用新的模式。
            </li>
          </ul>
        </ConfirmModal>
      )}
      {confirming === "rotate" && (
        <ConfirmModal
          title="轮换加密密钥"
          confirmLabel="轮换密钥"
          onClose={() => setConfirming(null)}
          onConfirm={async () => {
            await api.rotatePvfKey();
            notify("ok", "已换用新的 PVF 加密密钥");
            onChanged();
          }}
        >
          <Notice tone="warn">
            之前导出的加密版 Script.pvf 会全部失效。必须重新导出并分发给玩家，或通过热更新下发，否则玩家无法进入游戏。
          </Notice>
          <p>服务端的明文 Script.pvf 不受影响。</p>
        </ConfirmModal>
      )}
    </div>
  );
}

function PublishModal({
  kind,
  version,
  live,
  onClose,
  onDone,
}: Pending & { live?: PvfVersion; onClose: () => void; onDone: () => void }) {
  const notify = useToast();
  const [restart, setRestart] = useState(false);
  const [preview, setPreview] = useState<DryRunPreview | null>(null);
  const [previewError, setPreviewError] = useState<string | null>(null);
  const [previewing, setPreviewing] = useState(false);
  const verb = kind === "deploy" ? "部署" : "回滚";

  const runPreview = async () => {
    setPreviewing(true);
    setPreviewError(null);
    setPreview(null);
    try {
      setPreview(await api.previewDeployPvf(version.id, restart));
    } catch (err) {
      setPreviewError(errorMessage(err));
    }
    setPreviewing(false);
  };

  return (
    <ConfirmModal
      title={kind === "deploy" ? "部署这个版本" : "回滚到这个版本"}
      confirmLabel={restart ? `${verb}并重启频道` : verb}
      onClose={onClose}
      onConfirm={async () => {
        const body = { restart_channel: restart };
        if (kind === "deploy") await api.deployPvf(version.id, body);
        else await api.rollbackPvf(version.id, body);
        notify("ok", restart ? `已${verb}，频道正在重启` : `已${verb}，重启频道后生效`, {
          to: "/ops/channel",
          label: restart ? "查看启动日志" : "前往频道",
        });
        onDone();
      }}
    >
      <dl className="change">
        <div>
          <dt>当前现网</dt>
          <dd>{live ? live.note || live.filename : "未归档的 PVF"}</dd>
        </div>
        <div>
          <dt>替换为</dt>
          <dd>
            <b>{version.note || version.filename}</b>
            <small className="dim">
              {formatBytes(version.size)}，{formatTime(version.created_at)}
            </small>
          </dd>
        </div>
      </dl>
      <p>当前的 Script.pvf 会先备份，之后可以随时回滚。</p>
      <Checkbox
        checked={restart}
        onChange={(on) => {
          setRestart(on);
          setPreview(null);
        }}
      >
        同时重启频道
        <small>在线玩家会断开连接。不勾选时，新 PVF 要等下次重启才生效。</small>
      </Checkbox>
      {kind === "deploy" && (
        <div>
          <Button size="sm" busy={previewing} onClick={() => void runPreview()}>
            预演，不做修改
          </Button>
        </div>
      )}
      {previewError && <Notice>{previewError}</Notice>}
      {preview && (
        <Notice tone={preview.warnings.length > 0 ? "warn" : "ok"}>
          {preview.warnings.length > 0 ? (
            <ul>
              {preview.warnings.map((w) => (
                <li key={w}>{w}</li>
              ))}
            </ul>
          ) : (
            "预演通过，没有发现问题。"
          )}
        </Notice>
      )}
    </ConfirmModal>
  );
}

function UploadPanel() {
  const { upload, start, cancel, dismiss, completed } = useUpload();
  const [file, setFile] = useState<File | null>(null);
  const [note, setNote] = useState("");
  const [problem, setProblem] = useState<string | null>(null);
  const [dragging, setDragging] = useState(false);
  const input = useRef<HTMLInputElement>(null);

  useEffect(() => {
    if (completed === 0) return;
    setFile(null);
    setNote("");
  }, [completed]);

  const choose = (next: File | undefined) => {
    if (!next) return;
    if (!/\.pvf$/i.test(next.name)) {
      setProblem(`${next.name} 不是 .pvf 文件。`);
      return;
    }
    if (next.size === 0) {
      setProblem(`${next.name} 是空文件。`);
      return;
    }
    setProblem(null);
    setFile(next);
  };

  const drop = (e: DragEvent) => {
    e.preventDefault();
    setDragging(false);
    choose(e.dataTransfer.files[0]);
  };

  if (upload && upload.phase !== "failed") {
    const archiving = upload.phase === "archiving";
    const ratio = upload.total > 0 ? upload.loaded / upload.total : 0;
    return (
      <Panel>
        <div className="upload-live">
          <div className="upload-live-head">
            <strong>{upload.filename}</strong>
            <span>{archiving ? "已传完，服务端正在归档并计算哈希" : `${Math.floor(ratio * 100)}%`}</span>
          </div>
          <Progress value={archiving ? null : ratio} label="PVF 上传进度" />
          <div className="upload-live-foot">
            <span>
              {formatBytes(upload.loaded)} / {formatBytes(upload.total)}
              {!archiving &&
                upload.bytesPerSecond > 0 &&
                `，每秒 ${formatBytes(upload.bytesPerSecond)}，剩余约 ${formatDuration((upload.total - upload.loaded) / upload.bytesPerSecond)}`}
            </span>
            {!archiving && (
              <Button size="sm" onClick={cancel}>
                取消上传
              </Button>
            )}
          </div>
          <p className="field-hint">可以切换到其他页面，但不要关闭或刷新浏览器标签页。</p>
        </div>
      </Panel>
    );
  }

  return (
    <Panel>
      <div className="stack">
        {upload?.phase === "failed" && (
          <Notice
            action={
              <Button size="sm" onClick={dismiss}>
                知道了
              </Button>
            }
          >
            {upload.filename} 上传失败：{upload.error}
          </Notice>
        )}
        <div
          className={dragging ? "dropzone is-over" : "dropzone"}
          onDragOver={(e) => {
            e.preventDefault();
            setDragging(true);
          }}
          onDragLeave={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setDragging(false);
          }}
          onDrop={drop}
        >
          <Icon name="upload" size={26} />
          {file ? (
            <div>
              <strong>{file.name}</strong>
              <p>{formatBytes(file.size)}</p>
            </div>
          ) : (
            <div>
              <strong>把 Script.pvf 拖到这里</strong>
              <p>或从电脑中选择，支持 1 GB 以上的文件</p>
            </div>
          )}
          <Button onClick={() => input.current?.click()}>{file ? "换一个文件" : "选择文件"}</Button>
          <input
            ref={input}
            type="file"
            accept=".pvf"
            hidden
            aria-label="选择 PVF 文件"
            onChange={(e) => {
              choose(e.target.files?.[0]);
              e.target.value = "";
            }}
          />
        </div>
        {problem && <Notice>{problem}</Notice>}
        {file && (
          <div className="upload-form">
            <Field label="版本备注" hint="写明这次改了什么，回滚时靠它辨认版本。">
              {(p) => (
                <input
                  {...p}
                  className="input"
                  maxLength={200}
                  placeholder="例如：调整深渊爆率"
                  value={note}
                  onChange={(e) => setNote(e.target.value)}
                />
              )}
            </Field>
            <Button variant="primary" icon="upload" onClick={() => start(file, note.trim())}>
              上传并归档
            </Button>
          </div>
        )}
      </div>
    </Panel>
  );
}
