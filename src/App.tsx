import { tr, displayLocale } from "./i18n";
import { memo, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { currentWindow, isMyGo, runtime } from "mygo-runtime";
import { AgentIcon, CarbenLogo, Icon } from "./Icons";
import { Reader } from "./Reader";
import { SettingsView } from "./Settings";
import { ProjectSummary } from "./ProjectSummary";
import { StatsView } from "./Stats";
import { agentName, byAgentOrder, needles as toNeedles, projectName, when, windowLabel, workspaceLabels } from "./format";
import {
  Desktop,
  Library,
  Nodes,
  events,
  type Facets,
  type Filter,
  type NavTarget,
  type NodeStatus,
  type Progress,
  type SearchResult,
  type Session,
  type SessionHits,
  type Status,
} from "./mygo";

const PAGE = 60;
const MAX_RESULTS = 100;
const WS_DEFAULT = 10;
const MODEL_DEFAULT = 6;
/** The most sessions Library.sessions returns at once. */
const MAX_PAGE = 500;
/** Index updates done sooner than this, as those that follow a live session, show no progress. */
const PROGRESS_DELAY = 800;
const emptyFilter: Filter = { agents: [], hosts: [], models: [], workspace: "", since: 0, until: 0, subagents: false };

type Page = "sessions" | "stats" | "settings";

function initialPage(): Page {
  const saved = localStorage.getItem("carben.page");
  if (saved === "stats" || saved === "settings") return saved;
  return "sessions";
}

interface Selection {
  id: number;
  seq: number | null;
}

interface SavedUIState {
  page: Page;
  browsing: boolean;
  input: string;
  query: string;
  filter: Filter;
  selected: Selection | null;
}

export function App() {
  const [status, setStatus] = useState<Status | null>(null);
  const [progress, setProgress] = useState<Progress | null>(null);
  const [nodes, setNodes] = useState<NodeStatus[]>([]);
  const [facets, setFacets] = useState<(Facets & { subagents: boolean }) | null>(null);
  const [statsScope, setStatsScope] = useState<Filter>();
  const [filter, setFilter] = useState<Filter>(emptyFilter);
  const [browsing, setBrowsing] = useState(false);
  const [wsExpanded, setWsExpanded] = useState(false);
  const [wsQuery, setWsQuery] = useState("");
  const [modelsExpanded, setModelsExpanded] = useState(false);
  const [modelQuery, setModelQuery] = useState("");
  const [input, setInput] = useState("");
  const [query, setQuery] = useState("");
  const [list, setList] = useState<Session[]>([]);
  const [total, setTotal] = useState(0);
  const [results, setResults] = useState<SearchResult | null>(null);
  const [selected, setSelected] = useState<Selection | null>(null);
  const [toast, setToast] = useState("");
  const toastTimer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const showToast = useCallback((text: string) => {
    clearTimeout(toastTimer.current);
    setToast(text);
    toastTimer.current = setTimeout(() => setToast(""), 1800);
  }, []);
  const [version, setVersion] = useState(0); // bumped when the index changes
  const [page, setPage] = useState<Page>(initialPage);
  const [sidebar, setSidebar] = useState(false);
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState("");
  const [composing, setComposing] = useState(false);
  const [hydrated, setHydrated] = useState(() => !isMyGo());
  const paging = useRef(false);
  const dirtyWhileHidden = useRef(false);
  const generation = useRef(0);
  const manual = useRef(false); // the running update was asked for: show it at once
  const loaded = useRef<{ query: string; filter: Filter } | null>(null); // what the list shows
  const listed = useRef(0);
  listed.current = list.length;
  const scroll = useRef<HTMLDivElement>(null);
  const isWin = isMyGo() && runtime().platform === "win32";
  const modKey = (status?.platform ?? (isMyGo() ? runtime().platform : "")) === "darwin" ? "⌘" : "Ctrl+";
  const search = useRef<HTMLInputElement>(null);
  const searchBoxRef = useRef<HTMLDivElement>(null);
  const prevSearchRect = useRef<DOMRect | null>(null);
  const prevWorkspace = useRef(false);
  const hydratedRef = useRef(!isMyGo());
  const closeSidebar = useRef<HTMLButtonElement>(null);

  const activeFilterCount =
    filter.agents.length +
    filter.hosts.length +
    filter.models.length +
    (filter.workspace || filter.exactWorkspace ? 1 : 0) +
    (filter.since > 0 || filter.until > 0 ? 1 : 0) +
    (filter.subagents ? 1 : 0);
  const hasActiveFilter = activeFilterCount > 0;
  const isWorkspace = browsing || Boolean(query) || hasActiveFilter || selected !== null;

  const resetToHome = useCallback(() => {
    setSidebar(false);
    setBrowsing(false);
    setSelected(null);
    setFilter(emptyFilter);
    setInput("");
    setQuery("");
    requestAnimationFrame(() => search.current?.focus());
  }, []);

  // FLIP-animate the persistent search box between centered Home and Workspace column
  // without unmounting <input>, preserving focus and IME composition seamlessly.
  useLayoutEffect(() => {
    const wasHydrated = hydratedRef.current;
    hydratedRef.current = hydrated;
    if (page !== "sessions") {
      prevSearchRect.current = null;
      prevWorkspace.current = isWorkspace;
      return;
    }
    const el = searchBoxRef.current;
    if (!el) return;
    const next = el.getBoundingClientRect();
    const prev = prevSearchRect.current;
    const changed = prevWorkspace.current !== isWorkspace;
    prevWorkspace.current = isWorkspace;
    prevSearchRect.current = next;
    if (!wasHydrated || document.hidden || !changed || !prev || matchMedia("(prefers-reduced-motion: reduce)").matches) return;
    const dx = prev.left - next.left;
    const dy = prev.top - next.top;
    if (Math.abs(dx) < 2 && Math.abs(dy) < 2) return;
    el.animate(
      [
        { transform: `translate(${dx}px, ${dy}px)` },
        { transform: "translate(0, 0)" },
      ],
      { duration: 250, easing: "cubic-bezier(0.22, 1, 0.36, 1)" },
    );
  }, [isWorkspace, page, hydrated]);

  useEffect(() => {
    if (page !== "sessions") return;
    const syncRect = () => {
      if (searchBoxRef.current) prevSearchRect.current = searchBoxRef.current.getBoundingClientRect();
    };
    window.addEventListener("resize", syncRect);
    return () => window.removeEventListener("resize", syncRect);
  }, [page]);

  useEffect(() => {
    if (!sidebar) return;
    closeSidebar.current?.focus();
    const wide = matchMedia("(min-width: 981px)");
    const close = () => setSidebar(false);
    wide.addEventListener("change", close);
    return () => wide.removeEventListener("change", close);
  }, [sidebar]);

  useEffect(() => {
    void Library.status().then(setStatus);
    void Nodes.list().then(setNodes).catch(() => {});
    let latest: Progress | null = null;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let visible = false;
    const show = () => {
      visible = true;
      setProgress(latest);
    };
    const settle = () => {
      clearTimeout(timer);
      timer = undefined;
      visible = false;
      setProgress(null);
    };
    const offProgress = events.indexProgress.on((p) => {
      if (p.phase === "done") return settle();
      latest = p;
      if (visible || manual.current) show();
      else timer ??= setTimeout(show, PROGRESS_DELAY);
    });
    const offUpdated = events.indexUpdated.on((s) => {
      settle(); // a failed update reports no "done"
      setStatus(s);
    });
    const offChanged = events.libraryChanged.on((s) => {
      setStatus(s);
      if (document.hidden) {
        dirtyWhileHidden.current = true;
      } else {
        setVersion((v) => v + 1);
      }
    });
    const onVisibility = () => {
      if (!document.hidden && dirtyWhileHidden.current) {
        dirtyWhileHidden.current = false;
        setVersion((v) => v + 1);
      }
    };
    document.addEventListener("visibilitychange", onVisibility);
    const offNodes = events.nodesChanged.on(setNodes);
    const applyNav = (nav: NavTarget) => {
      if (nav.page === "sessions" || nav.page === "stats" || nav.page === "settings") {
        setSidebar(false);
        setStatsScope(undefined);
        setPage(nav.page);
        localStorage.setItem("carben.page", nav.page);
      }
      const navAgents = nav.agents ?? [];
      const navHosts = nav.hosts ?? [];
      const navQuery = (nav.query ?? "").trim();
      const navFilter: Filter = { ...emptyFilter, agents: navAgents, hosts: navHosts };
      if (nav.sessionId > 0) {
        setFilter(emptyFilter);
        setInput("");
        setQuery("");
        setBrowsing(false);
        setSelected({ id: nav.sessionId, seq: nav.seq ?? null });
        requestAnimationFrame(() => {
          document.querySelector(`[data-row="${nav.sessionId}"]`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
        });
      } else if (navQuery || navAgents.length > 0 || navHosts.length > 0) {
        setFilter(navFilter);
        setInput(navQuery);
        setQuery(navQuery);
        setSelected(null);
        setBrowsing(!navQuery && (navAgents.length > 0 || navHosts.length > 0));
        if (nav.focusSearch) {
          setTimeout(() => {
            search.current?.focus();
            search.current?.select();
          });
        }
      } else if (nav.focusSearch) {
        setTimeout(() => {
          search.current?.focus();
          search.current?.select();
        });
      }
    };
    let live = true;
    void Promise.all([
      Desktop.uiState().catch(() => ""),
      Desktop.takeNav().catch(() => null),
    ]).then(([raw, nav]) => {
      if (!live) return;
      if (raw) {
        try {
          const saved = JSON.parse(raw) as Partial<SavedUIState>;
          if (saved.page === "sessions" || saved.page === "stats" || saved.page === "settings") {
            setPage(saved.page);
          }
          if (typeof saved.browsing === "boolean") setBrowsing(saved.browsing);
          if (typeof saved.input === "string") setInput(saved.input);
          if (typeof saved.query === "string") setQuery(saved.query);
          if (saved.filter && typeof saved.filter === "object") {
            setFilter({ ...emptyFilter, ...saved.filter });
          }
          if (saved.selected && typeof saved.selected.id === "number") {
            setSelected({ id: saved.selected.id, seq: saved.selected.seq ?? null });
          }
        } catch {
          // Ignore malformed saved state.
        }
      }
      if (nav) applyNav(nav);
      setHydrated(true);
    });
    const offNav = events.appNavigate.on((nav) => {
      void Desktop.takeNav().catch(() => null);
      applyNav(nav);
    });
    return () => {
      live = false;
      clearTimeout(timer);
      clearTimeout(toastTimer.current);
      document.removeEventListener("visibilitychange", onVisibility);
      offProgress();
      offUpdated();
      offChanged();
      offNodes();
      offNav();
    };
  }, []);

  useEffect(() => {
    if (!hydrated) return;
    const snap: SavedUIState = { page, browsing, input, query, filter, selected };
    void Desktop.saveUIState(JSON.stringify(snap)).catch(() => {});
  }, [hydrated, page, browsing, input, query, filter, selected]);

  useEffect(() => {
    let live = true;
    Library.facets(filter.subagents)
      .then((f) => live && setFacets({ ...f, subagents: filter.subagents }))
      .catch((e) => live && showToast(String(e)));
    return () => {
      live = false;
    };
  }, [version, filter.subagents, showToast]);

  // A filter on a value that is gone, as a node removed, would hide everything.
  useEffect(() => {
    if (!facets || facets.subagents !== filter.subagents) return;
    const has = (counts: { value: string }[]) => (v: string) => counts.some((c) => c.value === v);
    const agents = filter.agents.filter(has(facets.agents));
    const hosts = filter.hosts.filter(has(facets.hosts));
    const knownModel = has(facets.models);
    const models = filter.models.filter((v) => v === "" || knownModel(v));
    if (agents.length !== filter.agents.length || hosts.length !== filter.hosts.length || models.length !== filter.models.length) {
      setFilter((f) => ({ ...f, agents, hosts, models }));
    }
  }, [facets, filter.agents, filter.hosts, filter.models, filter.subagents]);

  useEffect(() => {
    if (composing) return;
    if (!input.trim()) {
      setQuery("");
      return;
    }
    const t = setTimeout(() => setQuery(input.trim()), 90);
    return () => clearTimeout(t);
  }, [input, composing]);

  useEffect(() => {
    if (!hydrated) return;
    if (page !== "sessions") {
      loaded.current = null;
      return;
    }
    let live = true;
    // When only the index changed, the rows stay up and usable, as many as
    // were loaded, until the new ones replace them.
    const quiet = loaded.current?.query === query && loaded.current.filter === filter;
    const want = quiet ? Math.max(PAGE, listed.current) : PAGE;
    paging.current = true; // loadMore would add to rows about to be replaced
    if (!quiet) setBusy(true);
    setError("");
    const fetchRows = async () => {
      if (query) {
        const r = await Library.search(query, filter, MAX_RESULTS);
        if (live) setResults(r);
      } else {
        let sessions: Session[] = [];
        let total = 0;
        do {
          const p = await Library.sessions(filter, sessions.length, Math.min(want - sessions.length, MAX_PAGE));
          if (!live) return;
          sessions = sessions.concat(p.sessions);
          total = p.total;
          if (!p.sessions.length) break;
        } while (sessions.length < Math.min(want, total));
        setResults(null);
        setList(sessions);
        setTotal(total);
      }
      if (live) loaded.current = { query, filter };
    };
    fetchRows()
      .catch((e) => {
        if (!live) return;
        loaded.current = null;
        setError(String(e));
      })
      .finally(() => {
        if (!live) return;
        paging.current = false;
        setBusy(false);
      });
    return () => {
      live = false;
      generation.current++;
    };
  }, [hydrated, query, filter, version, page]);

  useEffect(() => {
    scroll.current?.scrollTo(0, 0);
  }, [query, filter]);

  const loadMore = async () => {
    if (busy || paging.current || query || results || list.length >= total) return;
    const current = generation.current;
    paging.current = true;
    try {
      const p = await Library.sessions(filter, list.length, PAGE);
      if (current === generation.current) {
        setList((l) => l.concat(p.sessions));
        setTotal(p.total);
      }
    } catch (e) {
      if (current === generation.current) showToast(String(e));
    } finally {
      if (current === generation.current) paging.current = false;
    }
  };

  // What the middle column shows, in order, for the arrow keys.
  const rows: { session: Session; hits?: SessionHits }[] = useMemo(
    () => (results ? results.sessions.map((h) => ({ session: h.session, hits: h })) : list.map((s) => ({ session: s }))),
    [results, list],
  );

  const open = useCallback((id: number, seq: number | null) => setSelected({ id, seq }), []);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.isComposing) return;
      if (e.key === "Escape" && sidebar) {
        setSidebar(false);
        requestAnimationFrame(() => search.current?.focus());
        return;
      }
      const mod = e.metaKey || e.ctrlKey;
      if (mod && e.key.toLowerCase() === "k") {
        e.preventDefault();
        go("sessions");
        setTimeout(() => {
          search.current?.focus();
          search.current?.select();
        });
        return;
      }
      if (page !== "sessions") return;
      if (e.key === "Escape" && document.activeElement === search.current && input) {
        setInput("");
        setQuery("");
        return;
      }
      if (!isWorkspace || busy || error || sidebar) return;
      if (e.key === "ArrowDown" || e.key === "ArrowUp") {
        const t = e.target as HTMLElement;
        if (t.tagName === "TEXTAREA" || (t.tagName === "INPUT" && t !== search.current)) return;
        e.preventDefault();
        const i = rows.findIndex((r) => r.session.id === selected?.id);
        const next = rows[Math.max(0, Math.min(rows.length - 1, i + (e.key === "ArrowDown" ? 1 : -1)))];
        if (next) {
          open(next.session.id, next.hits?.hits[0]?.seq ?? null);
          document.querySelector(`[data-row="${next.session.id}"]`)?.scrollIntoView({ block: "nearest", inline: "nearest" });
        }
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [rows, selected, open, page, sidebar, busy, error, isWorkspace, input]);

  const refresh = () => {
    manual.current = true;
    void Library.refresh().finally(() => {
      manual.current = false;
    });
  };

  function go(p: Page, scope?: Filter) {
    if (page !== p) setStatsScope(scope);
    setSidebar(false);
    setPage(p);
    localStorage.setItem("carben.page", p);
  }

  // From the stats page to the sessions behind a number.
  const drill = (patch: Partial<Filter>) => {
    setFilter({ ...emptyFilter, ...patch });
    setQuery("");
    setInput("");
    setSelected(null);
    setBrowsing(true);
    go("sessions");
  };

  // Open a specific session directly from the stats page.
  const openFromStats = (id: number, isSub: boolean, patch?: Partial<Filter>) => {
    setFilter({ ...emptyFilter, ...patch, subagents: Boolean(isSub || patch?.subagents) });
    setQuery("");
    setInput("");
    setBrowsing(false);
    setSelected({ id, seq: null });
    go("sessions");
  };

  const orderedAgents = useMemo(() => {
    const items = facets?.agents ?? [];
    return [...items].sort((a, b) => byAgentOrder(a.value, b.value));
  }, [facets?.agents]);

  const wsLabels = useMemo(() => workspaceLabels((facets?.workspaces ?? []).map((c) => c.value)), [facets?.workspaces]);
  const visibleWorkspaces = useMemo(() => {
    const all = facets?.workspaces ?? [];
    if (!wsExpanded) return all.slice(0, WS_DEFAULT);
    const q = wsQuery.trim().toLowerCase();
    if (!q) return all.slice(0, 100);
    return all
      .filter((c) => {
        const lbl = wsLabels.get(c.value);
        return c.value.toLowerCase().includes(q) || (lbl?.name.toLowerCase().includes(q) ?? false);
      })
      .slice(0, 100);
  }, [facets?.workspaces, wsExpanded, wsQuery, wsLabels]);

  const projectSelected = !!filter.workspace || !!filter.exactWorkspace;
  const selectedWsVisible = !filter.workspace || visibleWorkspaces.some((c) => c.value === filter.workspace);

  const visibleModels = useMemo(() => {
    const all = facets?.models ?? [];
    if (!modelsExpanded) {
      const top = all.slice(0, MODEL_DEFAULT);
      const seen = new Set(top.map((c) => c.value));
      for (const m of filter.models) {
        if (!seen.has(m)) {
          const found = all.find((c) => c.value === m);
          if (found) top.push(found);
        }
      }
      return top;
    }
    const q = modelQuery.trim().toLowerCase();
    if (!q) return all.slice(0, 100);
    return all.filter((c) => c.value.toLowerCase().includes(q)).slice(0, 100);
  }, [facets?.models, modelsExpanded, modelQuery, filter.models]);

  const needles = useMemo(() => toNeedles(query), [query]);
  const toggle = (key: "agents" | "hosts" | "models", v: string) =>
    setFilter((f) => ({ ...f, [key]: f[key].includes(v) ? f[key].filter((x) => x !== v) : [...f[key], v] }));

  const syncingNodes = nodes.some((n) => n.syncing);
  const nodeHasError = nodes.some((n) => !!n.lastError);
  const recentSessions = useMemo(() => list.slice(0, 5), [list]);

  return (
    <div className="shell">
      <header className={`topbar${isWin ? " has-win" : ""}`}>
        <div className="topbar-left">
          <span className="brand">Carben</span>
        </div>

        <nav className="topnav" aria-label={tr("页面")}>
          <button
            className={page === "sessions" ? "on" : ""}
            onClick={() => {
              if (page === "sessions" && isWorkspace) resetToHome();
              else go("sessions");
            }}
          >
            {tr("会话")}
          </button>
          <button className={page === "stats" ? "on" : ""} onClick={() => go("stats")}>
            {tr("统计")}
          </button>
          <button className={page === "settings" ? "on" : ""} onClick={() => go("settings")}>
            {tr("设置")}
            {(syncingNodes || nodeHasError) && <i className={`nav-dot${nodeHasError ? " err" : ""}`} aria-hidden="true" />}
          </button>
        </nav>

        <div className="topbar-right">
          {syncingNodes && (
            <button className="status-pill live" onClick={() => go("settings")}>
              <i className="pulse-dot" aria-hidden="true" />
              <span>{tr("节点同步中…")}</span>
            </button>
          )}
          {progress ? (
            <button className="status-pill live" onClick={() => go("settings")}>
              <i className="pulse-dot" aria-hidden="true" />
              <span>{progress.total > 0 ? tr("索引中 {0}/{1}", progress.done, progress.total) : tr("扫描中…")}</span>
            </button>
          ) : (
            status?.lastError && (
              <button className="status-pill err" title={status.lastError} onClick={() => go("settings")}>
                <span>{tr("索引出错")}</span>
              </button>
            )
          )}
          {isWin && <WindowButtons />}
        </div>
      </header>

      <div className={`body page-${page}${page === "sessions" ? (isWorkspace ? " is-workspace" : " is-home") : ""}${sidebar ? " show-side" : ""}`}>
        {page === "stats" && (
          <StatsView initialFilter={statsScope} hosts={facets?.hosts.map((c) => c.value) ?? []} version={version} onDrill={drill} onOpenSession={openFromStats} />
        )}
        {page === "settings" && (
          <SettingsView
            status={status}
            progress={progress}
            nodes={nodes}
            onRefresh={refresh}
          />
        )}
        {page === "sessions" && (
          <>
            {isWorkspace && sidebar && <button tabIndex={-1} className="side-cover" aria-label={tr("收起筛选")} onClick={() => setSidebar(false)} />}
            {isWorkspace && (
              <aside className="filters">
                <div className="filters-head">
                  <span>{tr("筛选")}</span>
                  <button className="ghost-btn side-toggle" ref={closeSidebar} onClick={() => setSidebar(false)}>
                    {tr("收起")}
                  </button>
                </div>
                {hasActiveFilter && (
                  <div className="filters-active">
                    <span>{tr("已启用 {0} 项筛选", activeFilterCount)}</span>
                    <button className="ghost-btn xs" onClick={() => setFilter(emptyFilter)}>
                      {tr("重置")}
                    </button>
                  </div>
                )}
                {(filter.since > 0 || filter.until > 0) && (
                  <Section title={tr("时间")}>
                    <button className="facet on" onClick={() => setFilter((f) => ({ ...f, since: 0, until: 0 }))}>
                      <span>{windowLabel(filter.since, filter.until)}</span>
                      <Icon name="close" className="facet-x" />
                    </button>
                  </Section>
                )}
                {facets && (
                  <>
                    <Section title="Agent">
                      {orderedAgents.map((c) => {
                        const on = filter.agents.includes(c.value);
                        return (
                          <label key={c.value} className={`facet${on ? " on" : ""}`}>
                            <input
                              className="sr-only"
                              type="checkbox"
                              checked={on}
                              onChange={() => toggle("agents", c.value)}
                            />
                            <AgentIcon agent={c.value} />
                            <span>{agentName(c.value)}</span>
                            <em className="num">{c.count}</em>
                            {on && <Icon name="check" className="facet-tick" />}
                          </label>
                        );
                      })}
                    </Section>
                    {facets.hosts.length > 1 && (
                      <Section title={tr("机器")}>
                        {facets.hosts.map((c) => {
                          const on = filter.hosts.includes(c.value);
                          return (
                            <label key={c.value} className={`facet${on ? " on" : ""}`}>
                              <input
                                className="sr-only"
                                type="checkbox"
                                checked={on}
                                onChange={() => toggle("hosts", c.value)}
                              />
                              <Icon name="server" className="facet-ico" />
                              <span>{c.value === "local" ? tr("本机") : c.value}</span>
                              <em className="num">{c.count}</em>
                              {on && <Icon name="check" className="facet-tick" />}
                            </label>
                          );
                        })}
                      </Section>
                    )}
                    {(facets.models.length > 0 || filter.models.includes("")) && (
                      <Section title={tr("模型")}>
                        {filter.models.includes("") && (
                          <button className="facet on" onClick={() => toggle("models", "")}>
                            <span>{tr("未记录")}</span>
                            <Icon name="close" className="facet-x" />
                          </button>
                        )}
                        {modelsExpanded && facets.models.length > MODEL_DEFAULT && (
                          <input
                            className="ws-filter"
                            type="search"
                            value={modelQuery}
                            onChange={(e) => setModelQuery(e.target.value)}
                            placeholder={tr("过滤模型…")}
                            aria-label={tr("过滤模型")}
                            spellCheck={false}
                          />
                        )}
                        {visibleModels.map((c) => {
                          const on = filter.models.includes(c.value);
                          return (
                            <label key={c.value} className={`facet${on ? " on" : ""}`} title={c.value}>
                              <input
                                className="sr-only"
                                type="checkbox"
                                checked={on}
                                onChange={() => toggle("models", c.value)}
                              />
                              <span className={`facet-box${on ? " on" : ""}`} aria-hidden="true">
                                {on && <Icon name="check" />}
                              </span>
                              <span>{c.value}</span>
                              <em className="num">{c.count}</em>
                            </label>
                          );
                        })}
                        {facets.models.length > MODEL_DEFAULT && (
                          <button
                            className="more-btn"
                            onClick={() => {
                              setModelsExpanded((e) => !e);
                              setModelQuery("");
                            }}
                          >
                            <Icon name="chevron" className={modelsExpanded ? "rot" : ""} />
                            <span>{modelsExpanded ? tr("收起") : tr("展开全部 ({0})", facets.models.length)}</span>
                          </button>
                        )}
                      </Section>
                    )}
                    <Section title={filter.exactWorkspace ? tr("仅此目录") : tr("目录")}>
                      {((filter.workspace && !selectedWsVisible) || (filter.exactWorkspace && !filter.workspace)) && (
                        <button className="facet on" onClick={() => setFilter((f) => ({ ...f, workspace: "", exactWorkspace: false }))} title={filter.workspace}>
                          <Icon name="folder" className="facet-ico" />
                          <span>{filter.workspace ? (wsLabels.get(filter.workspace)?.name ?? projectName(filter.workspace)) : tr("未记录目录")}</span>
                          <Icon name="close" className="facet-x" />
                        </button>
                      )}
                      {wsExpanded && facets.workspaces.length > WS_DEFAULT && (
                        <input
                          className="ws-filter"
                          type="search"
                          value={wsQuery}
                          onChange={(e) => setWsQuery(e.target.value)}
                          placeholder={tr("过滤目录…")}
                          aria-label={tr("过滤目录")}
                          spellCheck={false}
                        />
                      )}
                      {visibleWorkspaces.map((c) => {
                        const lbl = wsLabels.get(c.value) ?? { name: projectName(c.value), hint: "" };
                        const on = filter.workspace === c.value;
                        return (
                          <button
                            key={c.value}
                            className={`facet${on ? " on" : ""}`}
                            title={c.value}
                            onClick={() => setFilter((f) => ({ ...f, workspace: f.workspace === c.value ? "" : c.value, exactWorkspace: false }))}
                          >
                            <Icon name="folder" className="facet-ico" />
                            <span className="ws-label">
                              <span>{lbl.name}</span>
                              {lbl.hint && <small className="ws-hint">{lbl.hint}</small>}
                            </span>
                            {on ? <Icon name="close" className="facet-x" /> : <em className="num">{c.count}</em>}
                          </button>
                        );
                      })}
                      {facets.workspaces.length > WS_DEFAULT && (
                        <button
                          className="more-btn"
                          onClick={() => {
                            setWsExpanded((e) => !e);
                            setWsQuery("");
                          }}
                        >
                          <Icon name="chevron" className={wsExpanded ? "rot" : ""} />
                          <span>{wsExpanded ? tr("收起") : tr("展开全部 ({0})", facets.workspaces.length)}</span>
                        </button>
                      )}
                    </Section>
                    <div className="filters-foot">
                      <label className="facet sub-toggle">
                        <input
                          className="sr-only"
                          type="checkbox"
                          role="switch"
                          checked={filter.subagents}
                          onChange={(e) => setFilter((f) => ({ ...f, subagents: e.target.checked }))}
                        />
                        <span>{tr("包括子会话")}</span>
                        <span className={`mini-switch${filter.subagents ? " on" : ""}`} aria-hidden="true" />
                      </label>
                    </div>
                  </>
                )}
              </aside>
            )}

            <section className="list" inert={isWorkspace && sidebar}>
              {!isWorkspace && (
                <div className="home-hero">
                  <CarbenLogo size={42} className="home-logo" />
                  <h1>{tr("搜索你的编码会话")}</h1>
                  <p className="home-sub num">
                    {facets
                      ? tr("跨 {0} 台机器 · 共 {1} 个会话", Math.max(1, facets.hosts.length), facets.sessions.toLocaleString(displayLocale))
                      : tr("跨机器与 Agent 全文检索")}
                  </p>
                </div>
              )}

              <div className="search">
                {isWorkspace && (
                  <button className="side-toggle ghost-btn" onClick={() => setSidebar(true)} aria-expanded={sidebar}>
                    <Icon name="filter" />
                    <span>{tr("筛选")}</span>
                    {activeFilterCount > 0 && <b className="badge num">{activeFilterCount}</b>}
                  </button>
                )}
                <div className="search-box" ref={searchBoxRef}>
                  <Icon name="search" />
                  <input
                    ref={search}
                    aria-label={tr("搜索会话")}
                    onCompositionStart={() => setComposing(true)}
                    onCompositionEnd={() => setComposing(false)}
                    onKeyDown={(e) => {
                      if (e.key === "Enter" && !e.nativeEvent.isComposing) setQuery(input.trim());
                    }}
                    value={input}
                    onChange={(e) => setInput(e.target.value)}
                    placeholder={isWorkspace ? tr("搜索会话  {0}K", modKey) : tr("搜索标题、代码片段、命令或目录…")}
                    spellCheck={false}
                    autoFocus
                  />
                  {input ? (
                    <button
                      className="icon-clear"
                      aria-label={tr("清空搜索")}
                      title={tr("清空搜索 (Esc)")}
                      onClick={() => {
                        setInput("");
                        setQuery("");
                        search.current?.focus();
                      }}
                    >
                      <Icon name="close" />
                    </button>
                  ) : (
                    !isWorkspace && <kbd className="search-kbd">{modKey}K</kbd>
                  )}
                </div>
                {isWorkspace && (
                  <button className="icon-btn home-btn" title={tr("返回搜索首页")} aria-label={tr("返回搜索首页")} onClick={resetToHome}>
                    <Icon name="home" />
                  </button>
                )}
              </div>

              {!isWorkspace ? (
                <div className="home-below">
                  <div className="home-actions">
                    <button className="home-browse-btn" onClick={() => setBrowsing(true)}>
                      <Icon name="list" />
                      <span>{tr("浏览全部会话")}</span>
                      {total > 0 && <em className="num">{total.toLocaleString(displayLocale)}</em>}
                      <Icon name="arrowRight" className="home-browse-arrow" />
                    </button>
                    {orderedAgents.length > 0 && (
                      <div className="home-agents" role="group" aria-label={tr("按 Agent 浏览")}>
                        {orderedAgents.map((c) => (
                          <button
                            key={c.value}
                            className="home-agent-pill"
                            onClick={() => {
                              setFilter({ ...emptyFilter, agents: [c.value] });
                              setBrowsing(true);
                            }}
                          >
                            <AgentIcon agent={c.value} />
                            <span>{agentName(c.value)}</span>
                            <em className="num">{c.count}</em>
                          </button>
                        ))}
                      </div>
                    )}
                  </div>

                  {error ? (
                    <div className="empty" role="alert">
                      {error}
                    </div>
                  ) : (
                    recentSessions.length > 0 && (
                      <div className="home-recent">
                        <div className="home-recent-head">
                          <span>{tr("最近活跃")}</span>
                          <button className="ghost-btn xs" onClick={() => setBrowsing(true)}>
                            <span>{tr("查看全部")}</span>
                            <Icon name="arrowRight" />
                          </button>
                        </div>
                        <div className="home-recent-list">
                          {recentSessions.map((s) => (
                            <button key={s.id} className="home-recent-row" onClick={() => open(s.id, null)}>
                              <AgentIcon agent={s.agent} standalone />
                              <span className="home-recent-title">{s.title || tr("（无标题）")}</span>
                              {s.host !== "local" && <span className="host-tag">{s.host}</span>}
                              {s.workspace && (
                                <span className="home-recent-ws" title={s.workspace}>
                                  {projectName(s.workspace)}
                                </span>
                              )}
                              <time className="num" title={new Date(s.updatedAt).toLocaleString(displayLocale)}>
                                {when(s.updatedAt)}
                              </time>
                            </button>
                          ))}
                        </div>
                      </div>
                    )
                  )}
                </div>
              ) : (
                <>
                  {projectSelected && (
                    <ProjectSummary filter={filter} version={version} onOpen={() => go("stats", filter)} />
                  )}
                  {(!projectSelected || query || filter.subagents || error || busy) && (
                    <div className="count" role="status">
                      {error
                        ? tr("载入失败")
                        : busy
                          ? query
                            ? tr("正在搜索…")
                            : tr("正在载入…")
                          : results
                            ? results.messages > 0
                              ? tr("{0}{1} 条消息 · {2}{3} 个会话", results.messages, results.capped ? "+" : "", results.sessions.length === MAX_RESULTS ? tr("显示前") + " " : "", results.sessions.length)
                              : tr("{0}{1} 个会话", results.sessions.length === MAX_RESULTS ? tr("显示前") + " " : "", results.sessions.length)
                            : tr("{0} 个会话", total)}
                    </div>
                  )}
                  <div
                    className="rows"
                    ref={scroll}
                    aria-busy={busy}
                    inert={busy}
                    onScroll={(e) => {
                      const el = e.currentTarget;
                      if (el.scrollHeight - el.scrollTop - el.clientHeight < 400) void loadMore();
                    }}
                  >
                    {error ? (
                      <div className="empty" role="alert">
                        {error}
                      </div>
                    ) : (
                      rows.map(({ session, hits }) => (
                        <SessionRow key={session.id} session={session} hits={hits} selected={selected?.id === session.id} open={open} />
                      ))
                    )}
                    {!error && !busy && rows.length === 0 && <div className="empty">{query ? tr("没有找到匹配的消息") : tr("没有符合条件的会话")}</div>}
                  </div>
                </>
              )}
            </section>

            {isWorkspace && (
              <main className="main" inert={sidebar}>
                {selected ? (
                  <Reader
                    key={`${selected.id}:${selected.seq}`}
                    sessionId={selected.id}
                    focusSeq={selected.seq}
                    modKey={modKey}
                    needles={needles}
                    onToast={showToast}
                  />
                ) : (
                  <div className="reader empty">
                    <p>{tr("选一个会话来阅读")}</p>
                    <p className="keys">
                      {modKey}{tr("K 搜索 · ↑↓ 切换 ·")} {modKey}{tr("Shift+C 复制恢复命令")}
                    </p>
                  </div>
                )}
              </main>
            )}
          </>
        )}
      </div>
      {toast && <div className="toast">{toast}</div>}
    </div>
  );
}

/** Custom Windows caption buttons drawn in the frameless top bar. */
function WindowButtons() {
  const [maximized, setMaximized] = useState(false);

  useEffect(() => {
    let live = true;
    const sync = () => {
      void currentWindow
        .isMaximized()
        .then((v) => live && setMaximized(v))
        .catch(() => {});
    };
    sync();
    window.addEventListener("resize", sync);
    return () => {
      live = false;
      window.removeEventListener("resize", sync);
    };
  }, []);

  return (
    <div className="win-controls">
      <button className="win-btn" aria-label={tr("最小化")} title={tr("最小化")} onClick={() => void currentWindow.minimize()}>
        <svg viewBox="0 0 10 10" width="10" height="10" aria-hidden="true">
          <path d="M1 5h8" stroke="currentColor" strokeWidth="1" />
        </svg>
      </button>
      <button
        className="win-btn"
        aria-label={maximized ? tr("向下还原") : tr("最大化")}
        title={maximized ? tr("向下还原") : tr("最大化")}
        onClick={() => void currentWindow.toggleMaximize()}
      >
        {maximized ? (
          <svg viewBox="0 0 10 10" width="10" height="10" aria-hidden="true">
            <path d="M2.5 3.5h5v5h-5z M3.5 3.5V2h5v5h-1.5" fill="none" stroke="currentColor" strokeWidth="1" />
          </svg>
        ) : (
          <svg viewBox="0 0 10 10" width="10" height="10" aria-hidden="true">
            <rect x="1.5" y="1.5" width="7" height="7" fill="none" stroke="currentColor" strokeWidth="1" />
          </svg>
        )}
      </button>
      <button className="win-btn close" aria-label={tr("关闭")} title={tr("关闭")} onClick={() => void currentWindow.close()}>
        <svg viewBox="0 0 10 10" width="10" height="10" aria-hidden="true">
          <path d="M2 2l6 6M8 2l-6 6" stroke="currentColor" strokeWidth="1.1" />
        </svg>
      </button>
    </div>
  );
}

const SessionRow = memo(function SessionRow({
  session: s,
  hits,
  selected,
  open,
}: {
  session: Session;
  hits?: SessionHits;
  selected: boolean;
  open: (id: number, seq: number | null) => void;
}) {
  return (
    <div data-row={s.id} className={`row${selected ? " sel" : ""}`}>
      <button className="row-main" aria-current={selected} onClick={() => open(s.id, hits?.hits[0]?.seq ?? null)}>
        <span className="row-title">{s.title || tr("（无标题）")}</span>
        <span className="row-meta">
          <AgentIcon agent={s.agent} />
          <span>{agentName(s.agent)}</span>
          {s.host !== "local" && <span className="host">{s.host}</span>}
          <span className="ws" title={s.workspace}>
            {projectName(s.workspace)}
          </span>
          <time className="num" title={new Date(s.updatedAt).toLocaleString(displayLocale)}>
            {when(s.updatedAt)}
          </time>
        </span>
      </button>
      {hits?.hits.map((h) => (
        <button key={h.messageId} className="hit" onClick={() => open(s.id, h.seq)}>
          <span className={`role ${h.role}`}>{roleName(h.role, h.toolName)}</span>
          <Snippet text={h.snippet} ranges={h.ranges} />
        </button>
      ))}
      {hits && hits.count > hits.hits.length && <div className="more-hits">{tr("还有 {0} 处", hits.count - hits.hits.length)}</div>}
    </div>
  );
});

function roleName(role: string, tool: string): string {
  switch (role) {
    case "user":
      return tr("你");
    case "assistant":
      return tr("回答");
    case "thinking":
      return tr("思考");
    case "tool":
      return tool || tr("工具");
  }
  return role;
}

function Snippet({ text, ranges }: { text: string; ranges: { start: number; end: number }[] }) {
  const parts: React.ReactNode[] = [];
  let at = 0;
  ranges.forEach((r, i) => {
    if (r.start > at) parts.push(text.slice(at, r.start));
    parts.push(<mark key={i}>{text.slice(r.start, r.end)}</mark>);
    at = r.end;
  });
  parts.push(text.slice(at));
  return <span className="snippet">{parts}</span>;
}

function Section({ title, children }: { title: string; children: React.ReactNode }) {
  return (
    <div className="section">
      <h3>{title}</h3>
      {children}
    </div>
  );
}
