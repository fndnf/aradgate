import { memo, useDeferredValue, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { streamChannelLogs, type LogStreamState } from "../api/client";
import { downloadBlob } from "../lib/browser";
import { Button, Checkbox, CopyButton, Empty, Notice, Panel, Pill } from "./ui";

type Level = "error" | "warn" | "mark" | "plain";
interface Line {
  id: number;
  text: string;
  level: Level;
}

const TAIL = 200;
const MAX_LINES = 3000;
const FLUSH_MS = 120;

const ERROR = /\b(error|fatal|panic|exception|fail(ed|ure)?|segfault|segmentation fault|core dumped)\b|错误|失败|异常|崩溃/i;
const WARN = /\bwarn(ing)?\b|警告/i;
const levelOf = (text: string): Level => (ERROR.test(text) ? "error" : WARN.test(text) ? "warn" : "plain");

const STREAM_LABEL: Record<LogStreamState, string> = {
  connecting: "正在连接",
  live: "实时",
  reconnecting: "正在重连",
};

export function LogViewer() {
  const [lines, setLines] = useState<Line[]>([]);
  const [state, setState] = useState<LogStreamState>("connecting");
  const [streamError, setStreamError] = useState<string | null>(null);
  const [paused, setPaused] = useState(false);
  const [held, setHeld] = useState(0);
  const [follow, setFollow] = useState(true);
  const [level, setLevel] = useState<"all" | "warn" | "error">("all");
  const [query, setQuery] = useState("");
  const search = useDeferredValue(query.trim().toLowerCase());

  const queue = useRef<Line[]>([]);
  const pausedRef = useRef(false);
  const viewport = useRef<HTMLDivElement>(null);

  useEffect(() => {
    let nextId = 1;
    const push = (text: string, lineLevel: Level) => {
      queue.current.push({ id: nextId++, text, level: lineLevel });
      if (queue.current.length > MAX_LINES) queue.current.splice(0, queue.current.length - MAX_LINES);
    };
    const flush = window.setInterval(() => {
      if (pausedRef.current) {
        setHeld(queue.current.length);
        return;
      }
      if (queue.current.length === 0) return;
      const batch = queue.current;
      queue.current = [];
      setLines((prev) => [...prev, ...batch].slice(-MAX_LINES));
    }, FLUSH_MS);
    const stop = streamChannelLogs(TAIL, {
      onLines: (incoming) => incoming.forEach((l) => push(l.text, levelOf(l.text))),
      onState: (next, error) => {
        setState(next);
        if (next === "live") setStreamError(null);
        else if (error) setStreamError(error);
      },
      onResume: () => push(`连接已恢复，下面会重复显示最近的日志（最多 ${TAIL} 行）`, "mark"),
    });
    return () => {
      stop();
      window.clearInterval(flush);
      queue.current = [];
    };
  }, []);

  const visible = useMemo(
    () =>
      lines.filter(
        (l) =>
          l.level === "mark" ||
          ((level === "all" || l.level === "error" || (level === "warn" && l.level === "warn")) &&
            (!search || l.text.toLowerCase().includes(search))),
      ),
    [lines, level, search],
  );
  const errors = useMemo(() => lines.filter((l) => l.level === "error").length, [lines]);

  useLayoutEffect(() => {
    const el = viewport.current;
    if (follow && el) el.scrollTop = el.scrollHeight;
  }, [visible, follow]);

  const togglePause = () => {
    pausedRef.current = !paused;
    setPaused(!paused);
    setHeld(0);
  };

  return (
    <Panel
      title="实时日志"
      flush
      actions={
        <>
          {errors > 0 && <Pill tone="danger">{errors} 行报错</Pill>}
          <Pill tone={paused ? "warn" : state === "live" ? "ok" : "neutral"} dot>
            {paused ? (held > 0 ? `已暂停，${held} 行新日志` : "已暂停") : STREAM_LABEL[state]}
          </Pill>
        </>
      }
    >
      <div className="log-tools">
        <input
          className="input"
          type="search"
          aria-label="筛选日志"
          placeholder="筛选关键词"
          value={query}
          onChange={(e) => setQuery(e.target.value)}
        />
        <select
          className="input"
          aria-label="日志级别"
          value={level}
          onChange={(e) => setLevel(e.target.value as typeof level)}
        >
          <option value="all">全部级别</option>
          <option value="warn">警告和报错</option>
          <option value="error">仅报错</option>
        </select>
        <Checkbox checked={follow} onChange={setFollow}>
          自动滚动
        </Checkbox>
        <div className="log-tools-end">
          <Button size="sm" icon={paused ? "play" : "pause"} onClick={togglePause}>
            {paused ? "继续" : "暂停"}
          </Button>
          <CopyButton text={() => visible.map((l) => l.text).join("\n")} label="复制" />
          <Button
            size="sm"
            icon="download"
            disabled={visible.length === 0}
            onClick={() => {
              const stamp = new Date().toISOString().slice(0, 19).replace(/[:T]/g, "-");
              const text = visible.map((l) => l.text).join("\n") + "\n";
              downloadBlob(new Blob([text], { type: "text/plain;charset=utf-8" }), `channel-${stamp}.log`);
            }}
          >
            下载
          </Button>
        </div>
      </div>
      {streamError && state !== "live" && (
        <div className="pad">
          <Notice>日志流中断：{streamError} 正在自动重试。</Notice>
        </div>
      )}
      <div
        ref={viewport}
        className="log-view"
        tabIndex={0}
        role="log"
        aria-live="off"
        aria-label="频道日志"
        onScroll={(e) => {
          const el = e.currentTarget;
          if (el.scrollHeight - el.scrollTop - el.clientHeight > 40) setFollow(false);
        }}
      >
        {visible.length === 0 ? (
          <Empty title={lines.length === 0 ? "还没有日志" : "没有符合条件的日志"} />
        ) : (
          visible.map((l) => <LogRow key={l.id} text={l.text} level={l.level} />)
        )}
      </div>
    </Panel>
  );
}

const LogRow = memo(function LogRow({ text, level }: { text: string; level: Level }) {
  return <div className={`log-line log-${level}`}>{text || " "}</div>;
});
