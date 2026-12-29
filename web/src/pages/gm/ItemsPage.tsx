import { useEffect, useState } from "react";
import { Link, useNavigate } from "react-router-dom";
import * as gm from "../../api/gm";
import type { ItemIndexStatus } from "../../api/types";
import { AsyncBody } from "../../components/gm/controls";
import { useGm } from "../../components/gm/GmContext";
import { ItemSearch } from "../../components/gm/ItemSearch";
import { Button, Fact, Hash, Notice, PageHeader, Panel, Pill, Progress, type Tone } from "../../components/ui";
import { errorMessage } from "../../lib/errors";
import { formatTime } from "../../lib/format";
import { categoryLabel, formatCount } from "../../lib/gm";
import { useAsync } from "../../lib/useAsync";
import { useToast } from "../../state/ToastContext";

const POLL_MS = 1200;
const START_GRACE_MS = 5000;

export function ItemsPage() {
  const { addItem, batch } = useGm();
  const notify = useToast();
  const navigate = useNavigate();
  const [indexVersion, setIndexVersion] = useState("");

  return (
    <>
      <PageHeader title="物品库" description="按名称或代码检索本地 Script.pvf 物品，一键加入单发或批量邮件附件。" />
      <Panel title="物品检索" flush>
        <ItemSearch
          version={indexVersion}
          renderActions={(item) => (
            <>
              <Button
                size="sm"
                onClick={() => {
                  addItem("single", item);
                  navigate("/mail");
                }}
              >
                发送到单发邮件
              </Button>
              <Button
                size="sm"
                icon="plus"
                onClick={() => {
                  addItem("batch", item);
                  notify("ok", `${item.name || item.item_id} 已加入批量邮件，共 ${batch.attachments.length + 1} 件附件`, {
                    to: "/mail?mode=batch",
                    label: "去发送",
                  });
                }}
              >
                加入批量邮件清单
              </Button>
            </>
          )}
        />
      </Panel>
      <IndexPanel onIndexed={setIndexVersion} />
    </>
  );
}

const STATES: Record<ItemIndexStatus["state"], { label: string; tone: Tone }> = {
  idle: { label: "未在导入", tone: "neutral" },
  running: { label: "正在导入", tone: "info" },
  done: { label: "已完成", tone: "ok" },
  failed: { label: "导入失败", tone: "danger" },
};

function IndexPanel({ onIndexed }: { onIndexed: (version: string) => void }) {
  const notify = useToast();
  const [startedAt, setStartedAt] = useState(0);
  const [polling, setPolling] = useState(false);
  const [starting, setStarting] = useState(false);
  const state = useAsync(gm.getItemIndex, "", polling ? POLL_MS : undefined);
  const { data, reload } = state;
  const running = data?.state === "running";

  useEffect(() => {
    if (!data) return;
    setPolling(data.state === "running" || Date.now() - startedAt < START_GRACE_MS);
    if (data.state !== "running") onIndexed(`${data.pvf_sha256 ?? ""}:${data.finished_at ?? ""}:${data.total ?? ""}`);
  }, [data, startedAt, onIndexed]);

  const start = async () => {
    setStarting(true);
    try {
      await gm.startItemIndex();
      setStartedAt(Date.now());
      setPolling(true);
      reload();
    } catch (err) {
      notify("danger", `无法开始导入：${errorMessage(err)}`);
    }
    setStarting(false);
  };

  return (
    <Panel
      title="本地 PVF 物品代码"
      description={
        <>
          直接读取游戏服务器上的 Script.pvf，部署新 PVF 后也会自动刷新。也可在 <Link to="/ops/pvf">PVF 发布</Link> 核对哈希同步状态。
        </>
      }
      actions={
        <Button variant="primary" icon="refresh" busy={starting || running} onClick={() => void start()}>
          {running ? "正在导入" : "一键导入本地 PVF"}
        </Button>
      }
    >
      <AsyncBody state={state}>
        {(s) => (
          <div className="stack">
            {running && (
              <div className="upload-live">
                <div className="upload-live-head">
                  <strong>{s.phase ?? "正在解析物品"}</strong>
                  <span>
                    {s.progress !== null
                      ? `${Math.floor(s.progress * 100)}%`
                      : s.processed !== undefined && `已处理 ${formatCount(s.processed)}`}
                  </span>
                </div>
                <Progress value={s.progress} label="物品代码导入进度" />
                <p className="field-hint">可以切换到其他页面，导入会在服务端继续。</p>
              </div>
            )}
            {s.state === "failed" && <Notice>{s.error ?? "导入失败，服务端没有说明原因。"}</Notice>}
            {s.state === "done" && s.skipped && (
              <Notice tone="info">PVF 与上次导入时相同，沿用现有索引。</Notice>
            )}
            <dl className="facts facts-2">
              <Fact label="状态">
                <Pill tone={STATES[s.state].tone} dot>
                  {STATES[s.state].label}
                </Pill>
              </Fact>
              <Fact label="物品总数">{formatCount(s.total)}</Fact>
              <Fact label="本次新增">{formatCount(s.added)}</Fact>
              <Fact label="本次更新">{formatCount(s.updated)}</Fact>
              <Fact label="本次移除">{formatCount(s.removed)}</Fact>
              <Fact label="PVF 哈希">
                <Hash value={s.pvf_sha256 ?? ""} />
              </Fact>
              <Fact label="完成时间">{formatTime(s.finished_at)}</Fact>
            </dl>
            {s.categories.length > 0 && (
              <p className="dim">
                {s.categories.map((c) => `${categoryLabel(c.name)} ${formatCount(c.count)}`).join("，")}
              </p>
            )}
          </div>
        )}
      </AsyncBody>
    </Panel>
  );
}
