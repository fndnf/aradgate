import { useEffect, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router-dom";
import * as api from "../api/client";
import type { AuditLog } from "../api/types";
import { ActorBadge } from "../components/ActorBadge";
import { ConfirmModal } from "../components/ConfirmModal";
import { Modal } from "../components/Modal";
import { Button, Empty, Fact, LoadError, Loading, PageHeader, Panel, Pill } from "../components/ui";
import { auditActionLabel, auditModuleLabel, auditTargetLink } from "../lib/audit";
import { downloadBlob } from "../lib/browser";
import { errorMessage } from "../lib/errors";
import { formatTime } from "../lib/format";
import { useAsync } from "../lib/useAsync";
import { useToast } from "../state/ToastContext";

const PAGE_SIZE = 50;

export function AuditPage() {
  const notify = useToast();
  const [params, setParams] = useSearchParams();
  const urlModule = params.get("module") ?? "";
  const urlTarget = params.get("target") ?? "";
  const urlQuery = params.get("q") ?? "";
  const [moduleInput, setModuleInput] = useState(urlModule);
  const [keywordInput, setKeywordInput] = useState(urlQuery);
  const [filter, setFilter] = useState({ module: urlModule, target: urlTarget, q: urlQuery, page: 1 });
  const [selected, setSelected] = useState<AuditLog | null>(null);
  const [clearing, setClearing] = useState(false);
  const [busy, setBusy] = useState<"export" | "import" | null>(null);
  const [seenModules, setSeenModules] = useState<string[]>(["ops", "gm", "cdk", "bot", "auth", "audit"]);
  const fileInput = useRef<HTMLInputElement>(null);

  useEffect(() => {
    setModuleInput(urlModule);
    setKeywordInput(urlQuery);
    setFilter((f) =>
      f.module === urlModule && f.target === urlTarget && f.q === urlQuery
        ? f
        : { module: urlModule, target: urlTarget, q: urlQuery, page: 1 },
    );
  }, [urlModule, urlTarget, urlQuery]);

  const { data, error, loading, reload } = useAsync(
    (signal) => api.listAuditLogs({ ...filter, page_size: PAGE_SIZE }, signal),
    JSON.stringify(filter),
  );

  useEffect(() => {
    const next = { module: moduleInput.trim(), q: keywordInput.trim() };
    const timer = window.setTimeout(() => {
      setFilter((f) => (f.module === next.module && f.q === next.q ? f : { ...f, ...next, page: 1 }));
      setParams(
        (p) => {
          if (next.module) p.set("module", next.module);
          else p.delete("module");
          if (next.q) p.set("q", next.q);
          else p.delete("q");
          return p;
        },
        { replace: true },
      );
    }, 300);
    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [moduleInput, keywordInput]);

  useEffect(() => {
    if (!data) return;
    setSeenModules((seen) => {
      const all = new Set([...seen, ...data.items.map((l) => l.module).filter(Boolean)]);
      return all.size === seen.length ? seen : [...all].sort();
    });
  }, [data]);

  const run = async (kind: "export" | "import", task: () => Promise<void>) => {
    setBusy(kind);
    try {
      await task();
    } catch (err) {
      notify("danger", `${kind === "export" ? "导出" : "导入"}失败：${errorMessage(err)}`);
    }
    setBusy(null);
  };

  const pages = data ? Math.max(1, Math.ceil(data.total / PAGE_SIZE)) : 1;
  const filtered = filter.module !== "" || filter.target !== "" || filter.q !== "";

  return (
    <>
      <PageHeader
        title="操作日志"
        description="记录所有运维、GM 和授权操作，包括通过 Token 执行的操作。"
        actions={
          <>
            <Button
              icon="download"
              busy={busy === "export"}
              onClick={() =>
                void run("export", async () => {
                  const file = await api.exportAuditLogs({ module: filter.module, target: filter.target, q: filter.q });
                  downloadBlob(file.blob, file.filename);
                })
              }
            >
              {filtered ? "导出筛选结果" : "导出"}
            </Button>
            <Button icon="upload" busy={busy === "import"} onClick={() => fileInput.current?.click()}>
              导入
            </Button>
            <input
              ref={fileInput}
              type="file"
              hidden
              accept=".json,.jsonl,.ndjson"
              aria-label="选择日志文件"
              onChange={(e) => {
                const file = e.target.files?.[0];
                e.target.value = "";
                if (!file) return;
                void run("import", async () => {
                  const count = await api.importAuditLogs(file);
                  notify("ok", count === undefined ? "日志已导入" : `已导入 ${count} 条日志`);
                  reload();
                });
              }}
            />
            <Button variant="danger" onClick={() => setClearing(true)}>
              清空
            </Button>
          </>
        }
      />
      <Panel flush>
        <div className="log-tools">
          <input
            className="input"
            type="search"
            aria-label="关键词"
            placeholder="搜索操作、目标或操作人"
            value={keywordInput}
            onChange={(e) => setKeywordInput(e.target.value)}
          />
          <input
            className="input module-input"
            type="search"
            aria-label="模块"
            placeholder="全部模块"
            list="audit-modules"
            value={moduleInput}
            onChange={(e) => setModuleInput(e.target.value)}
          />
          <datalist id="audit-modules">
            {seenModules.map((m) => (
              <option key={m} value={m} />
            ))}
          </datalist>
          {filter.target && (
            <Button
              size="sm"
              variant="ghost"
              icon="close"
              onClick={() =>
                setParams(
                  (p) => {
                    p.delete("target");
                    return p;
                  },
                  { replace: true },
                )
              }
            >
              精确目标：{filter.target}
            </Button>
          )}
          <div className="log-tools-end">
            {data && <span className="dim">共 {data.total} 条</span>}
            <Button size="sm" icon="refresh" busy={loading && !!data} onClick={reload}>
              刷新
            </Button>
          </div>
        </div>
        {error && (
          <div className="pad">
            <LoadError message={error} onRetry={reload} />
          </div>
        )}
        {!data && loading && <Loading />}
        {data && data.items.length === 0 && (
          <Empty title={filtered ? "没有符合条件的日志" : "还没有操作记录"}>
            {filtered ? "换个关键词，或清除筛选条件。" : "部署、重启和密钥变更都会记录在这里。"}
          </Empty>
        )}
        {data && data.items.length > 0 && (
          <div className="table-wrap">
            <table>
              <thead>
                <tr>
                  <th>时间</th>
                  <th>操作人</th>
                  <th>模块</th>
                  <th>操作</th>
                  <th>目标</th>
                  <th>结果</th>
                  <th>
                    <span className="visually-hidden">详情</span>
                  </th>
                </tr>
              </thead>
              <tbody>
                  {data.items.map((log, i) => {
                  const targetTo = auditTargetLink(log.target);
                  return (
                    <tr key={log.id || i}>
                      <td className="nowrap">{formatTime(log.created_at)}</td>
                      <td>
                        <ActorBadge log={log} />
                      </td>
                      <td>
                        <Pill>{auditModuleLabel(log.module)}</Pill>
                      </td>
                      <td title={log.action}>{auditActionLabel(log.module, log.action)}</td>
                      <td className="cell-target" title={log.target}>
                        {targetTo ? <Link to={targetTo}>{log.target}</Link> : log.target || "—"}
                      </td>
                      <td>
                        <Pill tone={log.ok ? "ok" : "danger"} dot>
                          {log.ok ? "成功" : "失败"}
                        </Pill>
                      </td>
                      <td>
                        <div className="row-actions">
                          <Button size="sm" variant="ghost" onClick={() => setSelected(log)}>
                            详情
                          </Button>
                        </div>
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>
        )}
        {pages > 1 && (
          <div className="pager">
            <Button size="sm" disabled={filter.page <= 1} onClick={() => setFilter((f) => ({ ...f, page: f.page - 1 }))}>
              上一页
            </Button>
            <span>
              第 {filter.page} 页，共 {pages} 页
            </span>
            <Button size="sm" disabled={filter.page >= pages} onClick={() => setFilter((f) => ({ ...f, page: f.page + 1 }))}>
              下一页
            </Button>
          </div>
        )}
      </Panel>
      {selected && (
        <Modal title="日志详情" onClose={() => setSelected(null)}>
          <div className="modal-body">
            <dl className="facts">
              <Fact label="时间">{formatTime(selected.created_at)}</Fact>
              <Fact label="操作人">
                <ActorBadge log={selected} />
              </Fact>
              <Fact label="模块">
                {auditModuleLabel(selected.module)} <code className="dim">{selected.module || "—"}</code>
              </Fact>
              <Fact label="操作">
                {auditActionLabel(selected.module, selected.action)}{" "}
                <code className="dim">{selected.action || "—"}</code>
              </Fact>
              <Fact label="目标">{selected.target || "—"}</Fact>
              <Fact label="结果">{selected.error || selected.result || (selected.ok ? "成功" : "失败")}</Fact>
            </dl>
            {selected.params !== undefined && (
              <pre className="json">
                {typeof selected.params === "string" ? selected.params : JSON.stringify(selected.params, null, 2)}
              </pre>
            )}
          </div>
        </Modal>
      )}
      {clearing && (
        <ConfirmModal
          title="清空操作日志"
          confirmLabel="清空日志"
          requireText="清空"
          onClose={() => setClearing(false)}
          onConfirm={async () => {
            await api.clearAuditLogs();
            notify("ok", "操作日志已清空");
            setFilter((f) => ({ ...f, page: 1 }));
            reload();
          }}
        >
          <p>
            会删除服务端保存的全部日志{filtered ? "，不只是当前筛选结果" : ""}，无法恢复。如需留档，请先导出。
          </p>
        </ConfirmModal>
      )}
    </>
  );
}
