import { tr } from "./i18n";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { AgentIcon, Icon } from "./Icons";
import { Markdown } from "./Markdown";
import { PromptRail } from "./PromptRail";
import { Library, type Message, type Session } from "./mygo";
import { Step, summarize } from "./Steps";
import { agentName, copyIDOnly, fullTime, tokens, usd } from "./format";
import { initialWindow } from "./readerWindow";
import { SessionFind } from "./SessionFind";

const PAGE = 64;
/** A pause this long before a prompt gets the time written above it. */
const GAP = 30 * 60_000;

type View = "chat" | "steps";

interface Props {
  sessionId: number;
  modKey: string;
  focusSeq: number | null;
  needles: string[];
  onToast: (text: string) => void;
}

/** What the reader shows, in order: messages, and each tool call joined to its result. */
type Block =
  | { t: "user" | "assistant" | "think" | "context" | "summary" | "error"; m: Message; seq: number }
  | { t: "step"; call: Message | null; result: Message | null; seq: number };

function blocks(ms: Message[], showContext: boolean): Block[] {
  const out: Block[] = [];
  const calls = new Map<string, Extract<Block, { t: "step" }>>();
  for (const m of ms) {
    const seq = m.seq;
    switch (m.role) {
      case "user":
      case "assistant":
        if (m.kind === "image" || m.text.trim()) out.push({ t: m.role, m, seq });
        break;
      case "thinking":
        if (m.text.trim()) out.push({ t: "think", m, seq });
        break;
      case "tool": {
        if (m.kind === "tool_call") {
          const s = { t: "step" as const, call: m, result: null, seq };
          out.push(s);
          if (m.callId) calls.set(m.callId, s);
          break;
        }
        const s = m.callId ? calls.get(m.callId) : undefined;
        if (s && !s.result) s.result = m;
        else out.push({ t: "step", call: null, result: m, seq });
        break;
      }
      default:
        if (m.kind === "summary") out.push({ t: "summary", m, seq });
        else if (m.kind === "error") out.push({ t: "error", m, seq });
        else if (showContext && m.text.trim()) out.push({ t: "context", m, seq });
    }
  }
  return out;
}

const isWork = (b: Block) => b.t === "step" || b.t === "think" || b.t === "context";

/** One session, read from the top or opened at a search hit. */
export const Reader = memo(function Reader({ sessionId, focusSeq, modKey, needles: globalNeedles, onToast }: Props) {
  const [session, setSession] = useState<Session | null>(null);
  const [messages, setMessages] = useState<Message[]>([]);
  const prependHeight = useRef(0);
  const start = messages[0]?.seq ?? 0;
  const end = start + messages.length;
  const complete = !!session && end >= session.messageCount;
  const [command, setCommand] = useState("");
  const [showContext, setShowContext] = useState(false);
  const [view, setView] = useState<View>(() => (localStorage.getItem("carben.view") === "chat" ? "chat" : "steps"));
  const [error, setError] = useState("");
  const body = useRef<HTMLDivElement>(null);
  const loading = useRef(false);
  const request = useRef(0);
  const [cursor, setCursor] = useState({ seq: focusSeq, text: "" });
  const [finding, setFinding] = useState(false);
  const [findText, setFindText] = useState("");
  const findInput = useRef<HTMLInputElement>(null);
  const findButton = useRef<HTMLButtonElement>(null);
  const needles = useMemo(() => finding && findText ? [findText] : globalNeedles, [finding, findText, globalNeedles]);

  // The parent keys the reader by session and hit. Changing either also
  // discards any outstanding pagination requests from the previous reader.
  useEffect(() => {
    let live = true;
    const { from, limit } = initialWindow(focusSeq);
    Promise.all([Library.session(sessionId), Library.messages(sessionId, from, limit)])
      .then(([s, ms]) => {
        if (!live) return;
        if (!ms.length || (focusSeq != null && !ms.some((m) => m.seq === focusSeq))) {
          setError(tr("会话已更新，请重新搜索"));
          return;
        }
        setSession(s);
        setMessages(ms);
      })
      .catch((e) => live && setError(String(e instanceof Error ? e.message : e)));
    return () => {
      live = false;
    };
  }, [sessionId, focusSeq]);

  useEffect(() => {
    let live = true;
    setCommand("");
    if (!session || copyIDOnly(session.agent)) return;
    Library.resumeCommand(sessionId)
      .then((c) => live && setCommand(c))
      .catch(() => live && setCommand(""));
    return () => {
      live = false;
    };
  }, [session, sessionId]);

  const loadMore = async (earlier = false) => {
    if (loading.current || (earlier ? !start : complete)) return;
    const id = ++request.current;
    loading.current = true;
    try {
      const from = earlier ? Math.max(0, start - PAGE) : end;
      const more = await Library.messages(sessionId, from, earlier ? start - from : PAGE);
      if (id !== request.current) return;
      if (!more.length) throw new Error(tr("会话已更新，请重新打开"));
      if (earlier) prependHeight.current = body.current?.scrollHeight ?? 0;
      setMessages((ms) => earlier ? more.concat(ms) : ms.concat(more));
    } catch (e) {
      if (id !== request.current) return;
      onToast(String(e instanceof Error ? e.message : e));
      loading.current = false;
    }
  };

  useLayoutEffect(() => {
    loading.current = false;
    const el = body.current;
    if (el && prependHeight.current) {
      el.scrollTop += el.scrollHeight - prependHeight.current;
      prependHeight.current = 0;
    }
  }, [messages]);

  const items = useMemo(() => blocks(messages, showContext), [messages, showContext]);

  // A jump supersedes any in-flight page load or earlier jump. Reuse the
  // current window when possible, including its expanded tool details.
  const jumpTo = useCallback(async (seq: number, text = "") => {
    const id = ++request.current;
    loading.current = false;
    prependHeight.current = 0;
    if (seq < start || seq >= end) {
      loading.current = true;
      const { from, limit } = initialWindow(seq);
      try {
        const page = await Library.messages(sessionId, from, limit);
        if (id !== request.current) return;
        if (!page.some((m) => m.seq === seq)) throw new Error(tr("会话已更新，请重新打开"));
        setMessages(page);
      } catch (e) {
        if (id === request.current) {
          loading.current = false;
          onToast(String(e instanceof Error ? e.message : e));
        }
        return;
      }
    }
    setCursor({ seq, text });
  }, [start, end, sessionId, onToast]);

  useLayoutEffect(() => {
    const el = body.current;
    if (!el || !session) return;
    if (cursor.seq == null) {
      el.scrollTop = 0;
      return;
    }
    const target = el.querySelector<HTMLElement>(`[data-seq="${cursor.seq}"]`);
    if (target) {
      // A hit inside a step, or a run of steps, opens what holds it.
      for (let d = target.closest("details"); d; d = d.parentElement?.closest("details") ?? null) d.open = true;
      const box = target.closest<HTMLElement>(".step") ?? target;
      // Scroll only the messages, never the window around them.
      const match = cursor.text ? matchRanges(target, [cursor.text], 1)[0] : undefined;
      const top = match?.getClientRects()[0]?.top ?? target.getBoundingClientRect().top;
      el.scrollTop = Math.max(0, top - el.getBoundingClientRect().top + el.scrollTop - el.clientHeight / 3);
      box.classList.add("flash");
      const timer = setTimeout(() => box.classList.remove("flash"), 1600);
      return () => {
        clearTimeout(timer);
        box.classList.remove("flash");
      };
    }
  }, [session, cursor]);

  // Mark the words searched for, where the webview can.
  useEffect(() => {
    const reg = (globalThis as { CSS?: { highlights?: Map<string, unknown> } }).CSS?.highlights;
    if (!reg || typeof Highlight === "undefined") return;
    reg.delete("hit");
    const root = body.current;
    if (!root || needles.length === 0) return;
    const mark = () => {
      reg.set("hit", new Highlight(...matchRanges(root, needles, 2000)));
    };
    let raf = 0;
    const schedule = () => {
      if (raf) return;
      raf = requestAnimationFrame(() => {
        raf = 0;
        mark();
      });
    };
    mark();
    // A paged-in message or newly expanded tool brings new text nodes.
    const observer = new MutationObserver(schedule);
    observer.observe(root, { childList: true, subtree: true });
    return () => {
      if (raf) cancelAnimationFrame(raf);
      observer.disconnect();
      reg.delete("hit");
    };
  }, [session, needles, messages, view, showContext, cursor]);

  const readOnly = session && copyIDOnly(session.agent);
  const copyValue = readOnly ? session.nativeId : command;
  const copy = useCallback(() => {
    if (!copyValue) return;
    void Library.copyText(copyValue).then(() => onToast(readOnly ? tr("已复制会话 ID") : tr("已复制恢复命令")), () => onToast(tr("复制失败")));
  }, [copyValue, readOnly, onToast]);

  const openFind = useCallback(() => {
    setFinding(true);
    findInput.current?.focus();
    findInput.current?.select();
  }, []);
  const closeFind = useCallback(() => {
    setFinding(false);
    setFindText("");
    findButton.current?.focus();
  }, []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing || e.defaultPrevented || body.current?.closest("[inert]")) return;
      const mod = e.metaKey || e.ctrlKey;
      if (mod && !e.shiftKey && !e.altKey && e.key.toLowerCase() === "f") {
        e.preventDefault();
        openFind();
      } else if (finding && e.key === "Escape") {
        e.preventDefault();
        closeFind();
      } else if (mod && e.shiftKey && e.key.toLowerCase() === "c") {
        e.preventDefault();
        copy();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [copy, finding, openFind, closeFind]);

  const changeView = (v: View) => {
    setView(v);
    localStorage.setItem("carben.view", v);
  };

  const onScroll = () => {
    const el = body.current;
    if (el && el.scrollTop > 0 && el.scrollHeight - el.scrollTop - el.clientHeight < 180) void loadMore();
  };

  const onClick = (e: React.MouseEvent) => {
    const target = e.target as HTMLElement;
    const copyButton = target.closest(".copy-code");
    if (copyButton) {
      e.preventDefault();
      const code = copyButton.closest(".codeblock")?.querySelector("code")?.textContent ?? "";
      void Library.copyText(code).then(() => onToast(tr("已复制")), () => onToast(tr("复制失败")));
      return;
    }
    const a = target.closest("a");
    if (!a) return;
    e.preventDefault();
    const href = a.getAttribute("href") ?? "";
    if (/^https?:\/\//i.test(href)) void Library.openURL(href);
  };

  if (error) return <div className="reader empty">{error}</div>;
  if (!session) return <div className="reader empty">{tr("载入中…")}</div>;

  // Render runs of steps together: as they are, or folded into one line.
  const rows: React.ReactNode[] = [];
  let lastTime = 0;
  for (let i = 0; i < items.length; ) {
    const b = items[i]!;
    if (isWork(b)) {
      let j = i;
      while (j < items.length && isWork(items[j]!)) j++;
      const run = items.slice(i, j);
      if (view === "chat") {
        rows.push(<StepRun key={`run${b.seq}`} run={run} focusSeq={cursor.seq} workspace={session.workspace} />);
      } else {
        rows.push(
          <div key={`run${b.seq}`} className="steps">
            {run.map((w) => (
              <Work key={w.seq} b={w} focusSeq={cursor.seq} workspace={session.workspace} />
            ))}
          </div>,
        );
      }
      i = j;
      continue;
    }
    const m = b.t === "step" ? null : b.m;
    if (b.t === "user" && m && m.time && (!lastTime || m.time - lastTime > GAP)) {
      rows.push(
        <div key={`t${b.seq}`} className="time-sep">
          {fullTime(m.time)}
        </div>,
      );
    }
    if (m?.time) lastTime = m.time;
    rows.push(<Talk key={b.seq} b={b} open={b.seq === cursor.seq} />);
    i++;
  }

  return (
    <div className="reader">
      <header className="reader-head">
        <div className="reader-title">
          <h1 title={session.title}>{session.title || tr("（无标题）")}</h1>
          <button className="ghost-btn" ref={findButton} onClick={openFind} aria-expanded={finding}
            aria-label={tr("在此会话中查找")} title={`${tr("在此会话中查找")} (${modKey}F)`}>
            <Icon name="search" />
          </button>
        </div>
        <div className="meta">
          <span className="agent">
            <AgentIcon agent={session.agent} />
            {agentName(session.agent)}
          </span>
          <span>{session.host}</span>
          {session.subagent && <span className="chip">{tr("子会话 ·")} {session.subagent}</span>}
          <span title={tr("开始时间")}>{fullTime(session.startedAt)}</span>
          {session.model && <span>{session.model}</span>}
          <span title={tr("输入 / 输出 token")}>
            {tokens(session.tokensIn)} / {tokens(session.tokensOut)}
          </span>
          {session.cost > 0 && <span title={tr("按官方 API 标准单价估算（USD）")}>≈ {usd(session.cost, session.cost < 0.01)}</span>}
        </div>
        {session.workspace && (
          <div className="workspace">
            <code title={session.workspace}>{session.workspace}</code>
            {session.host === "local" && (
              <button className="ghost-btn xs" onClick={() => void Library.revealWorkspace(session.id).catch((e) => onToast(String(e.message ?? e)))}>
                <Icon name="folder" />
                <span>{tr("打开")}</span>
              </button>
            )}
          </div>
        )}
        <div className="resume">
          <code className="cmd" title={copyValue}>
            {readOnly ? tr("请在 {0} 中继续此会话", session.agent === "cursor" ? "Cursor" : "WorkBuddy") : command}
          </code>
          <button className="primary" disabled={!copyValue} onClick={copy} title="⌘⇧C / Ctrl+Shift+C">
            {readOnly ? tr("复制会话 ID") : tr("复制恢复命令")}
          </button>
        </div>
        <div className="toggles">
          <div className="seg" role="radiogroup" aria-label={tr("显示")}>
            {(
              [
                ["chat", tr("对话")],
                ["steps", tr("步骤")],
              ] as const
            ).map(([v, name]) => (
              <button key={v} role="radio" aria-checked={view === v} className={view === v ? "on" : ""} onClick={() => changeView(v)} title={v === "chat" ? tr("每段工具调用收成一行") : tr("逐个显示工具调用")}>
                {name}
              </button>
            ))}
          </div>
          <label className="inline-check">
            <input className="sr-only" type="checkbox" checked={showContext} onChange={(e) => setShowContext(e.target.checked)} />
            <span className={`facet-box${showContext ? " on" : ""}`} aria-hidden="true">
              {showContext && <Icon name="check" />}
            </span>
            <span>{tr("注入的上下文")}</span>
          </label>
          <span className="position">
            {focusSeq != null && (
              <button className="ghost-btn xs" onClick={() => { if (finding) closeFind(); void jumpTo(focusSeq); }}>
                {tr("回到命中")}
              </button>
            )}
            <span title={tr("已载入的消息范围")}>{start + 1}–{end} / {session.messageCount}</span>
          </span>
        </div>
        {finding && (
          <SessionFind sessionId={sessionId} includeContext={showContext} inputRef={findInput}
            onFind={(text, seq) => {
              setFindText(text);
              if (seq != null) void jumpTo(seq, text);
            }}
            onClose={closeFind}
          />
        )}
      </header>
      <div className={view === "chat" ? "reader-content chat" : "reader-content"}>
        <div className="messages" ref={body} onScroll={onScroll} onClick={onClick}>
          <div className="thread">
            {start > 0 && (
              <button className="more-pill" onClick={() => void loadMore(true)}>
                {tr("载入更早的消息")}
              </button>
            )}
            {items.length === 0 && <div className="empty">{tr("这一段没有可见消息，可勾选「注入的上下文」查看。")}</div>}
            {rows}
            {!complete && (
              <button className="more-pill" onClick={() => void loadMore()}>
                {tr("载入后续消息")}
              </button>
            )}
          </div>
        </div>
        {view === "chat" && (
          <PromptRail sessionId={sessionId} body={body} start={start} end={end} onSelect={jumpTo} onToast={onToast} />
        )}
      </div>
    </div>
  );
});

// Match individual text nodes without changing the rendered Markdown or
// removing the selection. The first range also locates a hit in long output.
function matchRanges(root: HTMLElement, needles: string[], limit: number) {
  const lower = needles.map((n) => n.toLowerCase()).filter(Boolean);
  const ranges: Range[] = [];
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    const original = n.nodeValue ?? "";
    const text = original.toLowerCase();
    if (text.length !== original.length) continue;
    for (const needle of lower) {
      for (let i = text.indexOf(needle); i >= 0; i = text.indexOf(needle, i + needle.length)) {
        const range = new Range();
        range.setStart(n, i);
        range.setEnd(n, i + needle.length);
        ranges.push(range);
        if (ranges.length === limit) return ranges;
      }
    }
  }
  return ranges;
}

/** A folded run of steps/thoughts in chat view; mounts children only when opened or targeted by a search hit. */
const StepRun = memo(function StepRun({ run, focusSeq, workspace }: { run: Block[]; focusSeq: number | null; workspace: string }) {
  const focused =
    focusSeq != null &&
    run.some((w) => (w.t === "step" ? w.call?.seq === focusSeq || w.result?.seq === focusSeq : w.m.seq === focusSeq));
  const [expanded, setExpanded] = useState(false);
  const label = useMemo(() => {
    const calls = run.flatMap((w) => (w.t === "step" ? [w.call] : []));
    const thoughts = run.filter((w) => w.t === "think").length;
    return summarize(calls, thoughts) || tr("上下文");
  }, [run]);
  return (
    <details className="run" onToggle={(e) => setExpanded(e.currentTarget.open)}>
      <summary>
        <Icon name="chevron" className="chev" />
        {label}
      </summary>
      {(focused || expanded) && (
        <div className="steps">
          {run.map((w) => (
            <Work key={w.seq} b={w} focusSeq={focusSeq} workspace={workspace} />
          ))}
        </div>
      )}
    </details>
  );
});

/** A step, a thought or injected context: the work between what is said. */
function Work({ b, workspace, focusSeq }: { b: Block; workspace: string; focusSeq: number | null }) {
  if (b.t === "step") {
    const focused = b.call?.seq === focusSeq || b.result?.seq === focusSeq;
    return <Step focused={focused} call={b.call} result={b.result} workspace={workspace} />;
  }
  const m = b.m;
  return <FoldedWork m={m} kind={b.t === "think" ? "think" : "context"} focused={m.seq === focusSeq} />;
}

/** A collapsed thinking or injected context block whose body mounts lazily on expand or search hit. */
const FoldedWork = memo(function FoldedWork({ m, kind, focused }: { m: Message; kind: "think" | "context"; focused: boolean }) {
  const [expanded, setExpanded] = useState(false);
  const first = useMemo(() => m.text.trimStart().slice(0, 180).split("\n", 1)[0] ?? "", [m.text]);
  const isThink = kind === "think";
  return (
    <details className={`step ${isThink ? "think" : "ctx"}`} data-seq={m.seq} onToggle={(e) => setExpanded(e.currentTarget.open)}>
      <summary>
        <Icon name={isThink ? "think" : "context"} />
        <span className="verb">{isThink ? tr("思考") : tr("上下文")}</span>
        <span className="target plain">{first}</span>
      </summary>
      {(focused || expanded) && (
        <div className="step-body">
          <div className="thought">{isThink ? <Markdown text={m.text} /> : m.text}</div>
          {m.truncated && <div className="cut">{tr("（过长，已截断）")}</div>}
        </div>
      )}
    </details>
  );
});

const SummaryDivider = memo(function SummaryDivider({ m, open }: { m: Message; open: boolean }) {
  const [expanded, setExpanded] = useState(false);
  return (
    <details className="divider" data-seq={m.seq} onToggle={(e) => setExpanded(e.currentTarget.open)}>
      <summary>{tr("上下文已压缩 · 查看摘要")}</summary>
      {(open || expanded) && <div className="thought">{m.text}</div>}
    </details>
  );
});

/** What the person and the agent said, and the markers between. */
function Talk({ b, open }: { b: Block; open: boolean }) {
  if (b.t === "step") return null;
  const m = b.m;
  const cut = m.truncated ? <div className="cut">{tr("（过长，已截断）")}</div> : null;
  switch (b.t) {
    case "user":
      return <UserBubble m={m} open={open} />;
    case "assistant":
      return (
        <div className="msg assistant" data-seq={m.seq}>
          {m.kind === "image" ? <span className="chip">{tr("图片")}</span> : <Markdown text={m.text} />}
          {cut}
        </div>
      );
    case "summary":
      return <SummaryDivider m={m} open={open} />;
    default:
      return (
        <div className="msg error" data-seq={m.seq}>
          {m.text}
        </div>
      );
  }
}

const LONG = 1400;

/** A prompt, on the right; a long one shows its start until opened. */
function UserBubble({ m, open }: { m: Message; open: boolean }) {
  const long = m.text.length > LONG || m.text.split("\n").length > 18;
  const [expanded, setExpanded] = useState(open);
  useLayoutEffect(() => {
    if (open && long) setExpanded(true);
  }, [open, long]);
  return (
    <div className="msg user" data-seq={m.seq}>
      <time title={fullTime(m.time)}>{fullTime(m.time).slice(11)}</time>
      <div className="bubble">
        <div className={long && !expanded ? "clip" : ""}>
          {m.kind === "image" ? <span className="chip">{tr("图片")}</span> : <Markdown text={m.text} />}
          {m.truncated && <div className="cut">{tr("（过长，已截断）")}</div>}
        </div>
        {long && (
          <button className="ghost-btn xs expand" onClick={() => setExpanded(!expanded)}>
            <Icon name="chevron" className={expanded ? "rot" : ""} />
            <span>{expanded ? tr("收起") : tr("展开全部")}</span>
          </button>
        )}
      </div>
    </div>
  );
}
