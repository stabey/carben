import { tr, displayLocale } from "./i18n";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { isMyGo, runtime } from "mygo-runtime";
import { AgentIcon, CarbenLogo, Icon } from "./Icons";
import { agentName, agentColors, copyIDOnly, byAgentOrder, projectName, tokens, when } from "./format";
import {
  Desktop,
  Library,
  Nodes,
  events,
  type Facets,
  type Filter,
  type Group,
  type NavTarget,
  type NodeStatus,
  type Progress,
  type Pulse,
  type Range,
  type SearchResult,
  type Session,
  type SessionHits,
  type Status,
  type Tokens,
} from "./mygo";
import "./tray.css";

const RECENT_LIMIT = 18;
const SEARCH_LIMIT = 25;

function sumTokens(t?: Tokens): number {
  if (!t) return 0;
  return t.input + t.cacheRead + t.cacheWrite + t.output;
}

function emptyFilter(): Filter {
  return { agents: [], hosts: [], models: [], workspace: "", since: 0, until: 0, subagents: false };
}

function navTo(patch: Partial<NavTarget> & Pick<NavTarget, "page">): NavTarget {
  return {
    page: patch.page,
    sessionId: patch.sessionId ?? 0,
    seq: patch.seq ?? null,
    focusSearch: patch.focusSearch ?? false,
    query: patch.query ?? "",
    agents: patch.agents ?? [],
    hosts: patch.hosts ?? [],
  };
}

interface TrayRow {
  session: Session;
  hits?: SessionHits;
}

export function TrayApp() {
  const [status, setStatus] = useState<Status | null>(null);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [nodes, setNodes] = useState<NodeStatus[]>([]);
  const [facets, setFacets] = useState<Facets | null>(null);
  const [pulse, setPulse] = useState<Pulse | null>(null);
  const [agentFilter, setAgentFilter] = useState<string>("");
  const [hostFilter, setHostFilter] = useState<string>("");
  const [input, setInput] = useState("");
  const [query, setQuery] = useState("");
  const [composing, setComposing] = useState(false);
  const [list, setList] = useState<Session[]>([]);
  const [totalSessions, setTotalSessions] = useState(0);
  const [results, setResults] = useState<SearchResult | null>(null);
  const [busy, setBusy] = useState(true);
  const [activeIdx, setActiveIdx] = useState(0);
  const [copiedId, setCopiedId] = useState<number | null>(null);
  const [version, setVersion] = useState(0);

  const searchRef = useRef<HTMLInputElement>(null);
  const copyTimer = useRef<number | null>(null);

  const platform = status?.platform ?? (isMyGo() ? runtime().platform : "");
  const isMac = platform === "darwin";
  const isLinux = platform === "linux";
  const modKey = isMac ? "⌘" : "Ctrl+";

  useEffect(() => {
    const focusInput = () => searchRef.current?.focus();
    focusInput();
    const raf = requestAnimationFrame(focusInput);
    const t = window.setTimeout(focusInput, 60);
    window.addEventListener("focus", focusInput);
    return () => {
      cancelAnimationFrame(raf);
      window.clearTimeout(t);
      window.removeEventListener("focus", focusInput);
    };
  }, []);

  useEffect(() => {
    void Library.status().then(setStatus);
    void Nodes.list().then(setNodes).catch(() => {});
    const offProgress = events.indexProgress.on((p) => {
      setProgress(p.phase === "done" ? null : p);
    });
    const offUpdated = events.indexUpdated.on(setStatus);
    const offChanged = events.libraryChanged.on((s) => {
      setStatus(s);
      if (!document.hidden) setVersion((v) => v + 1);
    });
    const onVisibility = () => {
      if (!document.hidden) {
        // Show cached rows immediately, then catch up on indexing and day changes.
        setVersion((v) => v + 1);
        searchRef.current?.focus();
        return;
      }
      setInput("");
      setQuery("");
      setComposing(false);
      setAgentFilter("");
      setHostFilter("");
      setResults(null);
      setActiveIdx(0);
      setCopiedId(null);
      document.querySelector(".tray-list")?.scrollTo(0, 0);
    };
    document.addEventListener("visibilitychange", onVisibility);
    const offNodes = events.nodesChanged.on(setNodes);
    return () => {
      if (copyTimer.current) window.clearTimeout(copyTimer.current);
      document.removeEventListener("visibilitychange", onVisibility);
      offProgress();
      offUpdated();
      offChanged();
      offNodes();
    };
  }, []);

  useEffect(() => {
    let live = true;
    void Library.facets(false)
      .then((f) => {
        if (!live) return;
        setFacets(f);
        setTotalSessions(f.sessions);
      })
      .catch(() => {});
    void Library.pulse()
      .then((p) => live && setPulse(p))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [version]);

  useEffect(() => {
    if (composing) return;
    if (!input.trim()) {
      setQuery("");
      return;
    }
    const t = window.setTimeout(() => setQuery(input.trim()), 80);
    return () => window.clearTimeout(t);
  }, [input, composing]);

  const filter = useMemo<Filter>(() => {
    const f = emptyFilter();
    if (agentFilter) f.agents = [agentFilter];
    if (hostFilter) f.hosts = [hostFilter];
    return f;
  }, [agentFilter, hostFilter]);

  useEffect(() => {
    let live = true;
    setBusy(true);
    const load = async () => {
      if (query) {
        const r = await Library.search(query, filter, SEARCH_LIMIT);
        if (live) setResults(r);
      } else {
        const page = await Library.sessions(filter, 0, RECENT_LIMIT);
        if (!live) return;
        setResults(null);
        setList(page.sessions);
        if (!agentFilter && !hostFilter) setTotalSessions(page.total);
      }
    };
    load()
      .catch(() => {})
      .finally(() => {
        if (live) {
          setBusy(false);
          setActiveIdx(0);
        }
      });
    return () => {
      live = false;
    };
  }, [query, filter, version, agentFilter, hostFilter]);

  const rows = useMemo<TrayRow[]>(
    () => (results ? results.sessions.map((h) => ({ session: h.session, hits: h })) : list.map((s) => ({ session: s }))),
    [results, list],
  );

  useEffect(() => {
    if (activeIdx >= rows.length && rows.length > 0) {
      setActiveIdx(rows.length - 1);
    }
  }, [rows.length, activeIdx]);

  const copyResume = useCallback(async (session: Session) => {
    try {
      const cmd = copyIDOnly(session.agent) ? session.nativeId : await Library.resumeCommand(session.id);
      await Library.copyText(cmd);
      setCopiedId(session.id);
      if (copyTimer.current) window.clearTimeout(copyTimer.current);
      copyTimer.current = window.setTimeout(() => setCopiedId(null), 1600);
    } catch {
      // Ignore transient errors if database is reloading.
    }
  }, []);

  const openSession = useCallback((row: TrayRow) => {
    void Desktop.openMain(
      navTo({
        page: "sessions",
        sessionId: row.session.id,
        seq: row.hits?.hits[0]?.seq ?? null,
      }),
    );
  }, []);

  const openSearchInMain = useCallback(() => {
    const q = input.trim();
    void Desktop.openMain(
      navTo({
        page: "sessions",
        focusSearch: true,
        query: q,
        agents: agentFilter ? [agentFilter] : [],
        hosts: hostFilter ? [hostFilter] : [],
      }),
    );
  }, [input, agentFilter, hostFilter]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      if (e.key === "Escape") {
        if (input) {
          e.preventDefault();
          setInput("");
          setQuery("");
          return;
        }
        if (agentFilter || hostFilter) {
          e.preventDefault();
          setAgentFilter("");
          setHostFilter("");
          return;
        }
        // Leave unhandled so MyGo natively dismisses the flyout.
        return;
      }
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        if (rows.length === 0) return;
        e.preventDefault();
        setActiveIdx((prev) => {
          const next = Math.max(0, Math.min(rows.length - 1, prev + (e.key === "ArrowDown" ? 1 : -1)));
          document.querySelector(`[data-tray-row="${next}"]`)?.scrollIntoView({ block: "nearest" });
          return next;
        });
        return;
      }
      if (e.key === "Enter") {
        if (e.shiftKey || (rows.length === 0 && input.trim())) {
          e.preventDefault();
          openSearchInMain();
          return;
        }
        if (rows.length === 0) return;
        const target = rows[activeIdx] ?? rows[0];
        if (!target) return;
        e.preventDefault();
        if (e.metaKey || e.ctrlKey) {
          openSession(target);
        } else {
          void copyResume(target.session);
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [input, agentFilter, hostFilter, rows, activeIdx, openSession, openSearchInMain, copyResume]);

  // Today's totals. The usage bar falls back to the past week on quiet days.
  const todayTurns = pulse?.today.turns ?? 0;
  const todaySessions = pulse?.today.sessions ?? 0;
  const todayTok = sumTokens(pulse?.today.tokens);
  const todayActive = todayTurns > 0 || todayTok > 0;

  const barAgents = useMemo<{ items: Group[]; fallback7d: boolean }>(() => {
    if (pulse && pulse.agents.length > 0 && todayActive) {
      const sorted = [...pulse.agents].sort((a, b) => byAgentOrder(a.key, b.key));
      return { items: sorted, fallback7d: false };
    }
    const byKey = new Map<string, Group>();
    for (const d of pulse?.days ?? []) {
      for (const g of d.agents) {
        const cur = byKey.get(g.key);
        if (cur) {
          cur.turns += g.turns;
          cur.sessions += g.sessions;
          cur.tokens = {
            input: cur.tokens.input + g.tokens.input,
            cacheRead: cur.tokens.cacheRead + g.tokens.cacheRead,
            cacheWrite: cur.tokens.cacheWrite + g.tokens.cacheWrite,
            output: cur.tokens.output + g.tokens.output,
          };
        } else {
          byKey.set(g.key, { ...g, tokens: { ...g.tokens } });
        }
      }
    }
    const items = [...byKey.values()].sort((a, b) => byAgentOrder(a.key, b.key));
    return { items, fallback7d: true };
  }, [pulse, todayActive]);

  const barTotal = useMemo(() => {
    const tokSum = barAgents.items.reduce((acc, g) => acc + sumTokens(g.tokens), 0);
    if (tokSum > 0) return { mode: "tokens" as const, total: tokSum };
    const turnSum = barAgents.items.reduce((acc, g) => acc + g.turns, 0);
    return { mode: "turns" as const, total: turnSum };
  }, [barAgents]);

  const availableAgents = useMemo(() => {
    const items = (facets?.agents ?? []).map((a) => a.value);
    return [...items].sort(byAgentOrder);
  }, [facets]);

  const availableHosts = useMemo(() => {
    const hosts = (facets?.hosts ?? []).map((h) => h.value);
    return hosts.length > 1 ? hosts : [];
  }, [facets]);

  const syncingNode = nodes.find((n) => n.syncing);
  const errorNode = nodes.find((n) => !!n.lastError);
  const isBusySync = !!(progress || status?.indexing || syncingNode);

  const tokenTip = useMemo(() => {
    const t = pulse?.today.tokens;
    if (!t || todayTok === 0) return "";
    const inTotal = t.input + t.cacheRead + t.cacheWrite;
    const cachePct = inTotal > 0 ? Math.round((t.cacheRead / inTotal) * 100) : 0;
    return tr("新输入 {0} · 缓存读 {1} ({2}%) · 输出 {3}", tokens(t.input), tokens(t.cacheRead), cachePct, tokens(t.output));
  }, [pulse, todayTok]);

  const quickChips = (availableAgents.length > 1 || availableHosts.length > 0) && (
    <div className="tray-chips" role="toolbar" aria-label={tr("快速筛选")}>
      <button
        className={`tray-chip${!agentFilter && !hostFilter ? " on" : ""}`}
        onClick={() => {
          setAgentFilter("");
          setHostFilter("");
        }}
      >
        {tr("全部")}
      </button>
      {availableAgents.map((a) => (
        <button
          key={a}
          className={`tray-chip${agentFilter === a ? " on" : ""}`}
          onClick={() => setAgentFilter((cur) => (cur === a ? "" : a))}
        >
          <AgentIcon agent={a} />
          <span>{agentName(a)}</span>
        </button>
      ))}
      {availableHosts.map((h) => (
        <button
          key={`host:${h}`}
          className={`tray-chip host${hostFilter === h ? " on" : ""}`}
          onClick={() => setHostFilter((cur) => (cur === h ? "" : h))}
        >
          <span>{h === "local" ? tr("本机") : h}</span>
        </button>
      ))}
    </div>
  );

  return (
    <div className={`tray-shell${isLinux ? " is-linux" : ""}`}>
      <header className="tray-head">
        <div className="tray-brand-wrap">
          <CarbenLogo size={18} className="tray-logo" />
          <span className="tray-brand">Carben</span>
          {errorNode ? (
            <button
              className="tray-pill err"
              title={errorNode.lastError}
              onClick={() => void Desktop.openMain(navTo({ page: "settings" }))}
            >
              <i className="tray-dot err" />
              <span>{errorNode.name} {tr("同步失败")}</span>
            </button>
          ) : syncingNode ? (
            <span className="tray-pill live">
              <i className="tray-dot live" />
              <span>{tr("同步")} {syncingNode.name}…</span>
            </span>
          ) : progress || status?.indexing ? (
            <span className="tray-pill live">
              <i className="tray-dot live" />
              <span>{progress && progress.total > 0 ? tr("索引 {0}/{1}", progress.done, progress.total) : tr("扫描中…")}</span>
            </span>
          ) : (
            <span className="tray-meta-top num">
              {totalSessions > 0 ? tr("{0} 会话", totalSessions.toLocaleString(displayLocale)) : tr("已就绪")}
              {nodes.length > 0 ? " " + tr("· {0} 机", nodes.length + 1) : ""}
            </span>
          )}
        </div>

        <div className="tray-head-actions">
          <button
            className={`tray-icon-btn${isBusySync ? " spinning" : ""}`}
            title={tr("同步节点并刷新索引")}
            aria-label={tr("刷新")}
            disabled={isBusySync}
            onClick={() => void Desktop.syncAndRefresh()}
          >
            <Icon name="refresh" />
          </button>
          <button
            className="tray-open-btn"
            title={tr("打开 Carben 主窗口")}
            onClick={() => {
              if (input.trim() || agentFilter || hostFilter) {
                openSearchInMain();
              } else {
                void Desktop.openMain(navTo({ page: "sessions" }));
              }
            }}
          >
            <span>{tr("主窗口")}</span>
            <Icon name="external" />
          </button>
        </div>
      </header>

      <div className="tray-search-wrap">
        <div className="tray-search">
          <Icon name="search" className="tray-search-ico" />
          <input
            ref={searchRef}
            type="search"
            value={input}
            placeholder={tr("直接搜索所有机器的会话…")}
            aria-label={tr("搜索会话")}
            autoFocus
            spellCheck={false}
            onChange={(e) => setInput(e.target.value)}
            onCompositionStart={() => setComposing(true)}
            onCompositionEnd={(e) => {
              setComposing(false);
              setInput(e.currentTarget.value);
            }}
          />
          {input && (
            <button
              className="tray-clear"
              aria-label={tr("清空搜索")}
              title={tr("清空 (Esc)")}
              onClick={() => {
                setInput("");
                setQuery("");
                searchRef.current?.focus();
              }}
            >
              <Icon name="close" />
            </button>
          )}
        </div>
      </div>

      {!query ? (
        <section className="tray-pulse">
          <button className="tray-pulse-link" onClick={() => void Desktop.openMain(navTo({ page: "stats" }))}>
            <span className="tray-pulse-title">{tr("今日")}</span>
            <span className="tray-pulse-arrow">{tr("统计 ›")}</span>
          </button>

          <div className="tray-metrics num">
            <div className="tray-metric">
              <strong>{todayTurns}</strong>
              <span>{tr("轮对话", todayTurns)}</span>
            </div>
            <span className="tray-sep">·</span>
            <div className="tray-metric">
              <strong>{todaySessions}</strong>
              <span>{tr("活跃会话", todaySessions)}</span>
            </div>
            <span className="tray-sep">·</span>
            <div className="tray-metric" title={tokenTip}>
              <strong>{tokens(todayTok)}</strong>
              <span>tokens</span>
            </div>
          </div>

          {barAgents.items.length > 0 && barTotal.total > 0 && (
            <div className="tray-bar-wrap">
              <div className="tray-stack-bar" title={barAgents.fallback7d ? tr("近 7 天各 Agent 占比") : tr("今日各 Agent 占比")}>
                {barAgents.items.map((g) => {
                  const v = barTotal.mode === "tokens" ? sumTokens(g.tokens) : g.turns;
                  if (v <= 0) return null;
                  const w = (v / barTotal.total) * 100;
                  return (
                    <span
                      key={g.key}
                      style={{ width: `${w}%`, background: agentColors[g.key] ?? "var(--accent)" }}
                      title={tr("{0}: {1} 轮 · {2} tokens", agentName(g.key), g.turns, tokens(sumTokens(g.tokens)))}
                    />
                  );
                })}
              </div>
              {barAgents.fallback7d && <span className="tray-bar-note">{tr("近 7 天")}</span>}
            </div>
          )}

          {quickChips}
        </section>
      ) : (
        <div className="tray-search-strip">
          {quickChips}
          <div className="tray-search-bar-meta">
            <span className="num">
              {busy
                ? tr("正在搜索…")
                : results
                  ? tr("找到 {0} 个会话{1}", results.sessions.length, results.messages > 0 ? " " + tr("· {0}{1} 条命中", results.messages, results.capped ? "+" : "") : "")
                  : tr("搜索结果")}
            </span>
            <button className="tray-link-btn" onClick={openSearchInMain}>
              <span>{tr("在主窗口查看全部")}</span>
              <Icon name="external" />
            </button>
          </div>
        </div>
      )}

      <div className="tray-list" role="listbox" aria-label={query ? tr("搜索结果") : tr("最近会话")}>
        {busy && rows.length === 0 ? (
          <div className="tray-empty">{tr("加载中…")}</div>
        ) : rows.length === 0 ? (
          <div className="tray-empty">{query ? tr("没有匹配的会话") : tr("还没有索引到会话")}</div>
        ) : (
          rows.map((row, idx) => {
            const s = row.session;
            const hit = row.hits?.hits[0];
            const copied = copiedId === s.id;
            const tok = s.tokensIn + s.tokensOut;
            return (
              <div
                key={s.id}
                data-tray-row={idx}
                role="option"
                aria-selected={idx === activeIdx}
                className={`tray-row${idx === activeIdx ? " active" : ""}`}
                onMouseEnter={() => setActiveIdx(idx)}
              >
                <button className="tray-row-main" onClick={() => openSession(row)}>
                  <div className="tray-row-title">
                    <AgentIcon agent={s.agent} />
                    <span>{s.title || tr("（无标题）")}</span>
                  </div>
                  <div className="tray-row-meta">
                    <span>{agentName(s.agent)}</span>
                    {s.host !== "local" && <span className="tray-host-tag">{s.host}</span>}
                    {s.workspace && (
                      <span className="tray-ws" title={s.workspace}>
                        {projectName(s.workspace)}
                      </span>
                    )}
                    <time>{when(s.updatedAt)}</time>
                    {tok > 0 && <span className="num">{tokens(tok)}</span>}
                  </div>
                  {hit && (
                    <div className="tray-hit">
                      <TraySnippet text={hit.snippet} ranges={hit.ranges} />
                    </div>
                  )}
                </button>
                <button
                  className={`tray-copy-btn${copied ? " copied" : ""}`}
                  title={copyIDOnly(s.agent) ? tr("复制会话 ID") : tr("复制恢复命令 (↵)")}
                  onClick={(e) => {
                    e.stopPropagation();
                    void copyResume(s);
                  }}
                >
                  {copied ? tr("✓ 已复制") : copyIDOnly(s.agent) ? "ID" : tr("复制")}
                </button>
              </div>
            );
          })
        )}
      </div>

      <footer className="tray-foot">
        <div className="tray-foot-left">
          <span className="tray-hint">{tr("↵ 复制 ·")} {modKey}{tr("↵ 阅读 · ⇧↵ 搜索")}</span>
        </div>
        <div className="tray-foot-right">
          <button onClick={() => void Desktop.openMain(navTo({ page: "stats" }))}>{tr("统计")}</button>
          <button onClick={() => void Desktop.openMain(navTo({ page: "settings" }))}>{tr("设置")}</button>
          <button className="quit" onClick={() => void Desktop.quit()}>
            {tr("退出")}
          </button>
        </div>
      </footer>
    </div>
  );
}

function TraySnippet({ text, ranges }: { text: string; ranges: Range[] }) {
  const parts: React.ReactNode[] = [];
  let at = 0;
  ranges.forEach((r, i) => {
    if (r.start > at) parts.push(text.slice(at, r.start));
    parts.push(<mark key={i}>{text.slice(r.start, r.end)}</mark>);
    at = r.end;
  });
  parts.push(text.slice(at));
  return <>{parts}</>;
}
