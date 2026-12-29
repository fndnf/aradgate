import { useEffect, useState, type FormEvent } from "react";
import { Link, useLocation, useNavigate } from "react-router-dom";
import * as api from "../../api/client";
import { ASSIST_KEYS, type AssistKey, type LauncherArch, type LauncherConfig, type RsaStatus } from "../../api/types";
import { ConfirmModal } from "../../components/ConfirmModal";
import { Modal } from "../../components/Modal";
import {
  Button,
  Checkbox,
  Fact,
  Field,
  Hash,
  LoadError,
  Loading,
  Notice,
  PageHeader,
  Panel,
  Pill,
  Switch,
} from "../../components/ui";
import { copyText, downloadBlob, isLoopback } from "../../lib/browser";
import { errorMessage } from "../../lib/errors";
import { formatTime } from "../../lib/format";
import { ASSIST_LABELS, PVF_PROTECTION_LABELS } from "../../lib/labels";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";
import { LauncherBackground } from "./LauncherBackground";

export function LauncherPage() {
  const config = useAsync(api.getLauncherConfig);
  const background = useAsync(api.getLauncherBackground);
  const { hash } = useLocation();

  useEffect(() => {
    if (hash === "#rsa") document.getElementById("rsa")?.scrollIntoView();
  }, [hash, config.data]);

  return (
    <>
      <PageHeader title="登录器与密钥" description="填好配置，生成 ZIP 发给玩家，解压到客户端目录即可使用。" />
      {config.data ? (
        <>
          <LauncherForm initial={config.data} customBackground={!!background.data} onBuilt={config.reload} />
          <LauncherBackground config={config.data} background={background} />
        </>
      ) : config.error ? (
        <LoadError message={config.error} onRetry={config.reload} />
      ) : (
        <Loading />
      )}
      <div id="rsa">
        <RsaPanel />
      </div>
    </>
  );
}

function gatewayProblem(value: string): string | null {
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return "请输入完整地址，例如 http://gate.example.com:8080";
  }
  return url.protocol === "http:" || url.protocol === "https:" ? null : "地址需要以 http:// 或 https:// 开头。";
}

function gameHostProblem(host: string): string | null {
  if (!host) return null;
  if (host.toLowerCase() === "start.dnf.tw") return "不能填 start.dnf.tw 本身，请填写你的游戏服域名或 IP。";
  const labels = host.split(".");
  const numeric = /^\d+$/.test(labels[labels.length - 1]);
  const ok = numeric
    ? labels.length === 4 && labels.every((l) => /^(0|[1-9]\d{0,2})$/.test(l) && Number(l) <= 255)
    : host.length <= 253 && labels.every((l) => /^[a-z\d]([a-z\d-]{0,61}[a-z\d])?$/i.test(l));
  return ok ? null : "只填域名或 IPv4 地址，不要带 http://、端口或路径。";
}

function exeName(value: string): string {
  const name = value.trim();
  if (!name) return api.DEFAULT_LAUNCHER_EXE;
  return /\.exe$/i.test(name) ? name : `${name}.exe`;
}

function exeProblem(name: string): string | null {
  // eslint-disable-next-line no-control-regex
  if (/[<>:"/\\|?*\u0000-\u001f]/.test(name)) return '文件名不能包含 < > : " / \\ | ? * 这些字符。';
  if (/^(con|prn|aux|nul|com\d|lpt\d)?\./i.test(name)) return "Windows 不允许使用这个文件名。";
  return null;
}

const ARCHES: { value: LauncherArch; name: string; detail: string }[] = [
  { value: "amd64", name: "Windows x64 (amd64)", detail: "绝大多数 Intel 和 AMD 电脑" },
  { value: "arm64", name: "Windows ARM64 (arm64)", detail: "骁龙笔记本等 ARM 电脑" },
];

function stripLauncherMeta({
  last_built_at: _lb,
  rebuild_recommended: _rr,
  rebuild_reasons: _rs,
  ...rest
}: LauncherConfig): LauncherConfig {
  return rest;
}

function LauncherForm({
  initial,
  customBackground,
  onBuilt,
}: {
  initial: LauncherConfig;
  customBackground: boolean;
  onBuilt: () => void;
}) {
  const notify = useToast();
  const navigate = useNavigate();
  const [saved, setSaved] = useState(() => stripLauncherMeta(initial));
  const [form, setForm] = useState<LauncherConfig>(() => ({
    ...stripLauncherMeta(initial),
    gateway_url: initial.gateway_url || window.location.origin,
  }));
  const [arch, setArch] = useState<LauncherArch>("amd64");
  const [busy, setBusy] = useState<"save" | "build" | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [leaveTo, setLeaveTo] = useState<string | null>(null);
  const protection = useAsync(api.getPvfProtection);
  const pvfMode = protection.data?.mode ?? initial.pvf_protection;

  const set = <K extends keyof LauncherConfig>(key: K, value: LauncherConfig[K]) =>
    setForm((f) => ({ ...f, [key]: value }));
  const setAssist = (key: AssistKey, on: boolean) =>
    setForm((f) => ({ ...f, assist_defaults: { ...f.assist_defaults, [key]: on } }));

  const cleaned: LauncherConfig = {
    ...form,
    server_name: form.server_name.trim(),
    gateway_url: form.gateway_url.trim().replace(/\/+$/, ""),
    game_host: form.game_host.trim().replace(/\.$/, ""),
    launcher_exe_name: exeName(form.launcher_exe_name ?? ""),
  };
  const dirty = JSON.stringify(cleaned) !== JSON.stringify(saved);

  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, [dirty]);
  const urlProblem = gatewayProblem(cleaned.gateway_url);
  const hostProblem = gameHostProblem(cleaned.game_host);
  const nameProblem = exeProblem(exeName(form.launcher_exe_name ?? ""));
  const valid = cleaned.server_name !== "" && !urlProblem && !hostProblem && !nameProblem;

  const save = async () => {
    await api.saveLauncherConfig(cleaned);
    setSaved(cleaned);
  };
  const run = async (kind: "save" | "build", task: () => Promise<void>) => {
    setBusy(kind);
    setError(null);
    try {
      await task();
    } catch (err) {
      setError(errorMessage(err));
    }
    setBusy(null);
  };

  const build = () =>
    run("build", async () => {
      // Launchers also read the saved config at run time, so it has to match what goes into the ZIP.
      if (dirty) await save();
      const current = await api.getPvfProtection().catch(() => null);
      const file = await api.buildLauncher({ arch, ...cleaned, pvf_protection: current?.mode ?? pvfMode });
      downloadBlob(file.blob, file.filename);
      notify("ok", `已生成 ${file.filename}`);
      onBuilt();
    });

  return (
    <form
      className="launcher"
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        if (valid) void run("save", async () => {
          await save();
          notify("ok", "登录器配置已保存");
        });
      }}
    >
      <Panel
        title="登录器配置"
        actions={
          <>
            {dirty && <Pill tone="warn">有未保存的修改</Pill>}
            <Button type="submit" busy={busy === "save"} disabled={!dirty || !valid || busy !== null}>
              保存配置
            </Button>
          </>
        }
      >
        <div className="stack">
          <div className="grid-2">
            <Field label="服务器名称">
              {(p) => (
                <input
                  {...p}
                  className="input"
                  required
                  maxLength={60}
                  value={form.server_name}
                  onChange={(e) => set("server_name", e.target.value)}
                />
              )}
            </Field>
            <Field
              label="网关地址"
              error={form.gateway_url ? urlProblem : null}
              hint={
                isLoopback(cleaned.gateway_url)
                  ? "这是本机地址，其他电脑上的玩家连不上。请换成玩家能访问的域名或 IP。"
                  : "玩家的登录器会连接这个地址。"
              }
            >
              {(p) => (
                <input
                  {...p}
                  className="input"
                  type="url"
                  required
                  value={form.gateway_url}
                  onChange={(e) => set("gateway_url", e.target.value)}
                />
              )}
            </Field>
          </div>
          <Field
            label="游戏服地址（免改 hosts）"
            error={hostProblem}
            hint={
              <>
                填入后会在游戏进程内自动将 <code>start.dnf.tw</code> 重定向到此域名/IP，玩家无需手动修改系统 <code>hosts</code>
                。若网关走了 CDN 反代，请填游戏服直连域名或 IP。
              </>
            }
          >
            {(p) => (
              <div className="input-action">
                <input
                  {...p}
                  className="input"
                  autoComplete="off"
                  autoCapitalize="none"
                  spellCheck={false}
                  placeholder="例如 game.example.com 或 203.0.113.10（留空则沿用系统 hosts）"
                  value={form.game_host}
                  onChange={(e) => set("game_host", e.target.value)}
                />
                <Button disabled={!!urlProblem} onClick={() => set("game_host", new URL(cleaned.gateway_url).hostname)}>
                  填入网关主机名
                </Button>
              </div>
            )}
          </Field>
          <Field label="公告" hint="显示在登录器首页，可以留空。">
            {(p) => (
              <textarea
                {...p}
                className="input"
                rows={4}
                value={form.announcement}
                onChange={(e) => set("announcement", e.target.value)}
              />
            )}
          </Field>
          <Field
            label="登录器文件名"
            error={nameProblem}
            hint={
              form.launcher_exe_name?.trim() && form.launcher_exe_name.trim() !== cleaned.launcher_exe_name
                ? `会保存为 ${cleaned.launcher_exe_name}`
                : "玩家解压后双击的文件，例如 AradGate登录器.exe。"
            }
          >
            {(p) => (
              <input
                {...p}
                className="input"
                maxLength={64}
                autoComplete="off"
                spellCheck={false}
                placeholder={api.DEFAULT_LAUNCHER_EXE}
                value={form.launcher_exe_name}
                onChange={(e) => set("launcher_exe_name", e.target.value)}
              />
            )}
          </Field>
          <Switch
            label="客户端热更新"
            hint="关闭时登录器直接进入登录界面。开启后启动时会检查并下载补丁。"
            checked={form.hot_update_enabled}
            onChange={(on) => set("hot_update_enabled", on)}
          />
          <Switch
            label="附带 0725 内辅"
            hint="把开源内辅模块一起打进安装包。"
            checked={form.include_assist}
            onChange={(on) => set("include_assist", on)}
          />
          <Switch
            label="附带 publickey.pem"
            hint="推荐关闭：登录器首次登录时会自动从网关静默同步 publickey.pem，避免分发包里暴露多余文件。"
            checked={form.include_publickey ?? false}
            onChange={(on) => set("include_publickey", on)}
          />
          <fieldset className="assist" disabled={!form.include_assist}>
            <legend>内辅默认开关</legend>
            <p className="field-hint">这里是初始状态，玩家可以在登录器里自行调整。</p>
            <div className="assist-grid">
              {ASSIST_KEYS.map((key) => (
                <Switch
                  key={key}
                  label={ASSIST_LABELS[key]}
                  checked={form.assist_defaults[key]}
                  disabled={!form.include_assist || (key !== "enabled" && !form.assist_defaults.enabled)}
                  onChange={(on) => setAssist(key, on)}
                />
              ))}
            </div>
          </fieldset>
        </div>
      </Panel>

      <Panel title="生成安装包" description="解压到客户端目录即可使用。">
        <div className="stack">
          {initial.rebuild_recommended && (
            <Notice tone="warn">
              <b>建议重新生成登录器</b>：
              {initial.rebuild_reasons?.length ? initial.rebuild_reasons.join("、") : "配置或密钥已更新"}。
            </Notice>
          )}
          {initial.last_built_at && !initial.rebuild_recommended && (
            <p className="field-hint">上次生成时间：{formatTime(initial.last_built_at)}</p>
          )}
          <fieldset className="arch">
            <legend className="visually-hidden">目标系统</legend>
            {ARCHES.map((a) => (
              <label key={a.value} className={arch === a.value ? "arch-option is-selected" : "arch-option"}>
                <input type="radio" name="arch" value={a.value} checked={arch === a.value} onChange={() => setArch(a.value)} />
                <span>
                  <b>{a.name}</b>
                  <small>{a.detail}</small>
                </span>
              </label>
            ))}
          </fieldset>
          <div className="linked-setting">
            <span>
              客户端 PVF 保护
              <Link
                to="/ops/pvf#protection"
                onClick={(e) => {
                  if (!dirty) return;
                  e.preventDefault();
                  setLeaveTo("/ops/pvf#protection");
                }}
              >
                前往设置
              </Link>
            </span>
            {pvfMode ? (
              <Pill tone={pvfMode === "none" ? "neutral" : "ok"} dot>
                {PVF_PROTECTION_LABELS[pvfMode].name}
              </Pill>
            ) : protection.loading ? (
              <span className="dim">读取中</span>
            ) : (
              <Pill tone="warn">读取失败</Pill>
            )}
          </div>
          {!pvfMode && protection.error && (
            <LoadError message={`无法确认 PVF 保护模式：${protection.error}`} onRetry={protection.reload} />
          )}
          <ZipContents
            exe={cleaned.launcher_exe_name || api.DEFAULT_LAUNCHER_EXE}
            assist={form.include_assist}
            encrypt={pvfMode === "encrypt"}
            gameHost={hostProblem ? "" : cleaned.game_host}
            publicKey={form.include_publickey ?? false}
            background={customBackground}
          />
          {error && <Notice>{error}</Notice>}
          <Button variant="primary" icon="download" busy={busy === "build"} disabled={!valid || busy !== null} onClick={() => void build()}>
            一键生成并下载登录器 ZIP
          </Button>
          {!valid && <p className="field-hint">先填写服务器名称、有效的网关地址和登录器文件名，并修正标红的内容。</p>}
          {valid && dirty && <p className="field-hint">生成前会先保存当前修改。</p>}
        </div>
      </Panel>
      {leaveTo && (
        <Modal title="有未保存的登录器配置" onClose={() => setLeaveTo(null)} locked={busy !== null}>
          <div className="modal-body">
            <p>直接前往设置页会丢失刚刚修改但未保存的登录器配置。</p>
            {error && <Notice>{error}</Notice>}
          </div>
          <div className="modal-foot">
            <Button onClick={() => setLeaveTo(null)} disabled={busy !== null}>
              留在此页
            </Button>
            <Button
              variant="danger"
              disabled={busy !== null}
              onClick={() => {
                const dest = leaveTo;
                setLeaveTo(null);
                navigate(dest);
              }}
            >
              放弃修改并离开
            </Button>
            <Button
              variant="primary"
              busy={busy === "save"}
              disabled={!valid || busy !== null}
              onClick={() =>
                void run("save", async () => {
                  await save();
                  notify("ok", "登录器配置已保存");
                  const dest = leaveTo;
                  setLeaveTo(null);
                  navigate(dest);
                })
              }
            >
              保存并前往
            </Button>
          </div>
        </Modal>
      )}
    </form>
  );
}

function ZipContents({
  exe,
  assist,
  encrypt,
  gameHost,
  publicKey,
  background,
}: {
  exe: string;
  assist: boolean;
  encrypt: boolean;
  gameHost: string;
  publicKey: boolean;
  background: boolean;
}) {
  const dll = assist || encrypt || gameHost !== "";
  const redirect = gameHost && `start.dnf.tw → ${gameHost}`;
  const dllDetail = [
    assist && "内辅模块",
    encrypt && (assist ? "并负责解密 PVF" : "透明加密需要，自动附带，用于解密 PVF"),
    redirect && `${assist || encrypt ? "并" : "免改 hosts 需要，自动附带，"}在游戏进程内重定向 ${redirect}`,
  ];
  const files: [path: string, detail: string][] = [
    [exe, "登录器，玩家双击运行"],
    ["aradgate/launcher.json", "网关地址和公告等配置"],
    ...(background ? ([["aradgate/background.img", "自定义登录器背景"]] satisfies [string, string][]) : []),
    ...(dll
      ? ([
          ["aradgate/assist_x86.dll", dllDetail.filter(Boolean).join("，")],
          [
            "aradgate/aradgate_assist.ini",
            [assist ? "内辅默认开关" : "模块配置", redirect && `域名重定向 ${redirect}`].filter(Boolean).join("，"),
          ],
        ] satisfies [string, string][])
      : []),
    ...(publicKey ? ([["publickey.pem", "登录公钥"]] satisfies [string, string][]) : []),
  ];
  return (
    <div className="zip">
      <h3>ZIP 内的文件</h3>
      <ul>
        {files.map(([path, detail]) => (
          <li key={path}>
            <code>{path}</code>
            <small>{detail}</small>
          </li>
        ))}
      </ul>
      {dll && (
        <p className="field-hint">
          登录器会自动把客户端原有的 <code>ijl15.dll</code> 备份为 <code>ijl15_orig.dll</code>，不需要手动改名。
        </p>
      )}
    </div>
  );
}

function RsaPanel() {
  const notify = useToast();
  const { data, error, reload } = useAsync(api.getRsa);
  const [modal, setModal] = useState<"import" | "regenerate" | null>(null);
  const [copying, setCopying] = useState(false);

  const withPem = async (use: (pem: string) => Promise<void> | void, current: RsaStatus) => {
    setCopying(true);
    try {
      await use(current.public_key_pem ?? (await api.getPublicKeyPem()));
    } catch (err) {
      notify("danger", `读取公钥失败：${errorMessage(err)}`);
    }
    setCopying(false);
  };

  return (
    <Panel
      title="RSA 登录密钥"
      description="服务端用私钥签发登录凭证，客户端用 publickey.pem 验证。两者必须配对。"
      actions={
        data && (
          <Pill tone={data.configured ? "ok" : "warn"} dot>
            {data.configured ? "已就绪" : "未生成"}
          </Pill>
        )
      }
    >
      {error && <LoadError message={error} onRetry={reload} />}
      {!data && !error && <Loading />}
      {data && (
        <div className="stack">
          <dl className="facts">
            <Fact label="公钥指纹">
              <Hash value={data.fingerprint} length={128} />
            </Fact>
            {data.bits && <Fact label="密钥长度">{data.bits} 位</Fact>}
            <Fact label="更新时间">{formatTime(data.updated_at)}</Fact>
          </dl>
          <div className="actions">
            <Button
              icon="copy"
              disabled={!data.configured || copying}
              onClick={() =>
                void withPem(async (pem) => {
                  if (await copyText(pem)) notify("ok", "已复制 publickey.pem 内容");
                  else notify("danger", "浏览器不允许复制，请改用下载。");
                }, data)
              }
            >
              复制 publickey.pem
            </Button>
            <Button
              icon="download"
              disabled={!data.configured || copying}
              onClick={() =>
                void withPem(
                  (pem) => downloadBlob(new Blob([pem], { type: "application/x-pem-file" }), "publickey.pem"),
                  data,
                )
              }
            >
              下载
            </Button>
            <Button onClick={() => setModal("import")}>导入密钥</Button>
            <Button variant={data.configured ? "danger" : "primary"} onClick={() => setModal("regenerate")}>
              {data.configured ? "重新生成" : "生成密钥"}
            </Button>
          </div>
        </div>
      )}
      {modal === "regenerate" && (
        <ConfirmModal
          title={data?.configured ? "重新生成 RSA 密钥" : "生成 RSA 密钥"}
          confirmLabel={data?.configured ? "重新生成" : "生成密钥"}
          tone={data?.configured ? "danger" : "primary"}
          requireText={data?.configured ? "重新生成" : undefined}
          onClose={() => setModal(null)}
          onConfirm={async () => {
            await api.updateRsa({ regenerate: true });
            notify("ok", "已生成新的 RSA 密钥");
            reload();
          }}
        >
          {data?.configured ? (
            <p>
              现有私钥会被替换，已发给玩家的登录器将无法登录。完成后需要重新生成并分发登录器，并把新的 publickey.pem
              放到游戏服务端。
            </p>
          ) : (
            <p>会生成一对 2048 位 RSA 密钥，私钥只保存在服务端。</p>
          )}
        </ConfirmModal>
      )}
      {modal === "import" && (
        <ImportRsaModal
          replacing={data?.configured ?? false}
          onClose={() => setModal(null)}
          onDone={() => {
            notify("ok", "RSA 密钥已导入");
            reload();
          }}
        />
      )}
    </Panel>
  );
}

function ImportRsaModal({ replacing, onClose, onDone }: { replacing: boolean; onClose: () => void; onDone: () => void }) {
  const [privateKey, setPrivateKey] = useState("");
  const [publicKey, setPublicKey] = useState("");
  const [accepted, setAccepted] = useState(!replacing);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);

  const looksPrivate = /-----BEGIN (RSA )?PRIVATE KEY-----/.test(privateKey);
  const looksPublic = publicKey.trim() === "" || /-----BEGIN (RSA )?PUBLIC KEY-----/.test(publicKey);

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(null);
    try {
      await api.updateRsa({
        private_key_pem: privateKey.trim() + "\n",
        ...(publicKey.trim() ? { public_key_pem: publicKey.trim() + "\n" } : {}),
      });
    } catch (err) {
      setError(errorMessage(err));
      setBusy(false);
      return;
    }
    onDone();
    onClose();
  };

  return (
    <Modal title="导入 RSA 密钥" onClose={onClose} locked={busy}>
      <form onSubmit={submit}>
        <div className="modal-body">
          <Field
            label="私钥（PEM）"
            hint="未加密的 2048 位 RSA 私钥。"
            error={privateKey && !looksPrivate ? "这不是未加密的 PEM 私钥，请连同首尾标记行一起粘贴。" : null}
          >
            {(p) => (
              <textarea
                {...p}
                className="input mono"
                rows={7}
                spellCheck={false}
                autoComplete="off"
                value={privateKey}
                onChange={(e) => setPrivateKey(e.target.value)}
              />
            )}
          </Field>
          <Field
            label="公钥（PEM，可选）"
            hint="留空时由私钥推导。"
            error={looksPublic ? null : "这不是 PEM 公钥。"}
          >
            {(p) => (
              <textarea
                {...p}
                className="input mono"
                rows={4}
                spellCheck={false}
                autoComplete="off"
                value={publicKey}
                onChange={(e) => setPublicKey(e.target.value)}
              />
            )}
          </Field>
          {window.location.protocol === "http:" && !isLoopback(window.location.origin) && (
            <Notice tone="warn">当前通过 HTTP 访问，私钥会以明文经过网络。建议改用 HTTPS 或在服务器本机操作。</Notice>
          )}
          {replacing && (
            <Checkbox checked={accepted} onChange={setAccepted}>
              我了解现有密钥会被替换
              <small>如果新密钥与旧的不同，已分发的登录器需要重新生成。</small>
            </Checkbox>
          )}
          {error && <Notice>{error}</Notice>}
        </div>
        <div className="modal-foot">
          <Button onClick={onClose} disabled={busy}>
            取消
          </Button>
          <Button type="submit" variant="danger" busy={busy} disabled={!looksPrivate || !looksPublic || !accepted}>
            导入密钥
          </Button>
        </div>
      </form>
    </Modal>
  );
}
