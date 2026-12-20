import { tr, displayLocale } from "./i18n";
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { AgentIcon, Icon } from "./Icons";
import { agentName, agentColors, byAgentOrder, modelPalette, projectName, projectRange, tokens as compact, usd, windowLabel, workspaceLabels } from "./format";
import {
  Library,
  type Day,
  type DepthBucket,
  type Filter,
  type Group,
  type Hour,
  type HourCell,
  type Stats,
  type Tokens,
  type ToolStat,
  type TopSession,
} from "./mygo";

// The stats page: time range + multi-select agent/model/machine filtering,
// adaptive hourly/daily/weekly/monthly trends, 7x24 coding rhythm, tool action
// spectrum, token anatomy, session depth, top sessions, and drill-downs.

const RANGES = [
  { key: "1", label: tr("1 天") },
  { key: "7", label: tr("一周") },
  { key: "30", label: tr("30 天") },
  { key: "all", label: tr("全部") },
  { key: "custom", label: tr("自定义") },
] as const;
type RangeKey = (typeof RANGES)[number]["key"];
type CustomMode = "days" | "dates";
type TrendMode = "agent" | "model";
type TrendMetric = "tokens" | "cost" | "turns" | "tools";
type SchedMetric = "turns" | "tokens" | "cost" | "tools";

const monthName = new Intl.DateTimeFormat(displayLocale, { month: "short" });
const WEEKDAYS = [tr("一"), tr("二"), tr("三"), tr("四"), tr("五"), tr("六"), tr("日")];
const UNKNOWN_MODEL = tr("未记录");
const OTHER_MODELS = tr("其他");
const MAX_MODEL_SERIES = 6;
const CATEGORY_LABELS: Record<string, string> = {
  read: tr("读取"),
  shell: tr("运行命令"),
  edit: tr("编辑"),
  write: tr("写入"),
  search: tr("搜索"),
  agent: tr("子任务"),
  plan: tr("计划"),
  web: tr("网页"),
  mcp: "MCP",
  script: tr("脚本"),
  other: tr("其他"),
};
const CATEGORY_COLORS: Record<string, string> = {
  read: "var(--series-1)",
  shell: "var(--series-2)",
  edit: "var(--series-3)",
  write: "var(--series-4)",
  search: "var(--series-5)",
  agent: "var(--series-6)",
  plan: "var(--series-1)",
  web: "var(--series-3)",
  mcp: "var(--series-5)",
  script: "var(--series-4)",
  other: "var(--muted)",
};

const pad = (n: number) => String(n).padStart(2, "0");
const sum = (t: Tokens) => t.input + t.cacheRead + t.cacheWrite + t.output;
const count = (n: number) => n.toLocaleString(displayLocale);
const hostName = (h: string) => (h === "local" ? tr("本机") : h);
const modelLabel = (m: string) => m || UNKNOWN_MODEL;
const pct = (part: number, whole: number) => (whole > 0 ? Math.round((part / whole) * 100) : 0);

function parseDay(s: string): Date {
  const [y = 0, m = 1, d = 1] = s.split("-").map(Number);
  return new Date(y, m - 1, d);
}
const dayKey = (d: Date) => `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
const addDays = (d: Date, n: number) => new Date(d.getFullYear(), d.getMonth(), d.getDate() + n);
const dayLabel = (d: Date) => tr("{0}月{1}日 周{2}", d.getMonth() + 1, d.getDate(), WEEKDAYS[(d.getDay() + 6) % 7]);
const daysBetweenInclusive = (a: string, b: string) =>
  Math.max(1, Math.round((parseDay(b).getTime() - parseDay(a).getTime()) / 86_400_000) + 1);

function addTokens(a: Tokens, b: Tokens): Tokens {
  return { input: a.input + b.input, cacheRead: a.cacheRead + b.cacheRead, cacheWrite: a.cacheWrite + b.cacheWrite, output: a.output + b.output };
}
const noTokens: Tokens = { input: 0, cacheRead: 0, cacheWrite: 0, output: 0 };

function cacheRate(t: Tokens): number | null {
  const inp = t.input + t.cacheRead + t.cacheWrite;
  return inp > 0 ? Math.round((t.cacheRead / inp) * 100) : null;
}

function initialRangeState(today: string): { range: RangeKey; customMode: CustomMode; customDays: number; customStart: string; customEnd: string } {
  const saved = localStorage.getItem("carben.statsRange");
  let range: RangeKey = "30";
  let customDays = Math.max(1, Math.min(3650, Number(localStorage.getItem("carben.statsCustomDays")) || 90));
  let customMode: CustomMode = localStorage.getItem("carben.statsCustomMode") === "dates" ? "dates" : "days";
  if (saved === "1" || saved === "7" || saved === "30" || saved === "all" || saved === "custom") {
    range = saved;
  } else if (saved === "90" || saved === "365") {
    // Gracefully migrate legacy presets into custom duration.
    range = "custom";
    customMode = "days";
    customDays = Number(saved);
  }
  const savedStart = localStorage.getItem("carben.statsCustomStart");
  const savedEnd = localStorage.getItem("carben.statsCustomEnd");
  const customEnd = savedEnd && /^\d{4}-\d{2}-\d{2}$/.test(savedEnd) ? savedEnd : today;
  const customStart =
    savedStart && /^\d{4}-\d{2}-\d{2}$/.test(savedStart) ? savedStart : dayKey(addDays(parseDay(customEnd), -(customDays - 1)));
  return { range, customMode, customDays, customStart, customEnd };
}

export function StatsView({
  initialFilter,
  hosts: initialHosts,
  version,
  onDrill,
  onOpenSession,
}: {
  initialFilter?: Filter;
  hosts: string[];
  version: number;
  onDrill: (f: Partial<Filter>) => void;
  onOpenSession: (id: number, isSub: boolean, patch?: Partial<Filter>) => void;
}) {
  const today = dayKey(new Date());
  const init = useMemo(() => initialRangeState(today), [today]);

  // A session list can carry a precise hourly interval. Don't round that to a
  // calendar day or overwrite the user's usual stats range on entry.
  const [range, setRange] = useState<RangeKey | { since: number; until: number }>(() =>
    initialFilter ? projectRange(initialFilter.since, initialFilter.until) : init.range,
  );
  const [customMode, setCustomMode] = useState<CustomMode>(init.customMode);
  const [customDays, setCustomDays] = useState<number>(init.customDays);
  const [customDaysDraft, setCustomDaysDraft] = useState<string>(String(init.customDays));
  const [customStart, setCustomStart] = useState<string>(init.customStart);
  const [customEnd, setCustomEnd] = useState<string>(init.customEnd);

  const [groupBy, setGroupBy] = useState<TrendMode>(() => (localStorage.getItem("carben.statsGroup") === "model" ? "model" : "agent"));
  const [trendMetric, setTrendMetric] = useState<TrendMetric>(() => {
    const v = localStorage.getItem("carben.statsMetric");
    return v === "cost" || v === "turns" || v === "tools" ? v : "tokens";
  });

  const [selectedAgents, setSelectedAgents] = useState<string[]>(initialFilter?.agents ?? []);
  const [selectedModels, setSelectedModels] = useState<string[]>(initialFilter?.models ?? []);
  const [selectedHosts, setSelectedHosts] = useState<string[]>(initialFilter?.hosts ?? []);
  const [project, setProject] = useState<string | null>(initialFilter?.workspace || (initialFilter?.exactWorkspace ? "" : null));
  const [exact, setExact] = useState(!!initialFilter?.exactWorkspace);
  const [data, setData] = useState<Stats | null>(null);
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(true);

  const effectiveStart = customMode === "days" ? dayKey(addDays(parseDay(today), -(customDays - 1))) : customStart;
  const effectiveEnd = customMode === "days" ? today : customEnd;
  const effectiveCustomDays = customMode === "days" ? customDays : daysBetweenInclusive(effectiveStart, effectiveEnd);

  const { since, until } = useMemo(() => {
    if (typeof range === "object") return range;
    if (range === "1") {
      const nowHour = Math.floor(Date.now() / 3600_000) * 3600_000;
      return { since: nowHour - 23 * 3600_000, until: 0 };
    }
    if (range === "7") return { since: addDays(parseDay(today), -6).getTime(), until: 0 };
    if (range === "30") return { since: addDays(parseDay(today), -29).getTime(), until: 0 };
    if (range === "all") return { since: 0, until: 0 };
    const startMs = parseDay(effectiveStart).getTime();
    const endMs = customMode === "days" && effectiveEnd === today ? 0 : addDays(parseDay(effectiveEnd), 1).getTime();
    return { since: startMs, until: endMs };
  }, [range, today, customMode, effectiveStart, effectiveEnd]);

  const scope = useMemo(() => ({
    since, until, agents: selectedAgents, models: selectedModels, hosts: selectedHosts,
    workspace: project ?? "", exactWorkspace: exact,
  }), [since, until, selectedAgents, selectedModels, selectedHosts, project, exact]);

  useEffect(() => {
    let live = true;
    setLoading(true);
    Library.stats(scope)
      .then((s) => {
        if (!live) return;
        setData(s);
        setError("");
      })
      .catch((e) => live && setError(String(e)))
      .finally(() => live && setLoading(false));
    return () => {
      live = false;
    };
  }, [scope, version]);

  const chooseRange = (r: RangeKey) => {
    setRange(r);
    localStorage.setItem("carben.statsRange", r);
    if (r === "custom") setCustomDaysDraft(String(effectiveCustomDays));
  };
  const applyCustomDays = (raw: string) => {
    setCustomDaysDraft(raw);
    const n = Math.floor(Number(raw));
    if (!Number.isFinite(n) || n < 1) return;
    const clamped = Math.max(1, Math.min(3650, n));
    setCustomMode("days");
    setCustomDays(clamped);
    const start = dayKey(addDays(parseDay(today), -(clamped - 1)));
    setCustomStart(start);
    setCustomEnd(today);
    localStorage.setItem("carben.statsCustomMode", "days");
    localStorage.setItem("carben.statsCustomDays", String(clamped));
  };
  const applyCustomDates = (start: string, end: string) => {
    if (!start || !end) return;
    const [s, e] = start <= end ? [start, end] : [end, start];
    const span = daysBetweenInclusive(s, e);
    setCustomMode("dates");
    setCustomStart(s);
    setCustomEnd(e);
    setCustomDays(span);
    setCustomDaysDraft(String(span));
    localStorage.setItem("carben.statsCustomMode", "dates");
    localStorage.setItem("carben.statsCustomStart", s);
    localStorage.setItem("carben.statsCustomEnd", e);
    localStorage.setItem("carben.statsCustomDays", String(span));
  };

  const chooseGroup = (m: TrendMode) => {
    setGroupBy(m);
    localStorage.setItem("carben.statsGroup", m);
  };
  const chooseMetric = (m: TrendMetric) => {
    setTrendMetric(m);
    localStorage.setItem("carben.statsMetric", m);
  };

  const hasFilters = project !== null || selectedAgents.length > 0 || selectedModels.length > 0 || selectedHosts.length > 0;

  const availableAgents = useMemo(() => [...(data?.availableAgents ?? [])].sort(byAgentOrder), [data?.availableAgents]);
  const availableHosts = data?.availableHosts.length ? data.availableHosts : initialHosts;
  const availableModels = data?.availableModels ?? [];
  const projects = useMemo(() => {
    const paths = data?.availableProjects ?? [];
    const labels = workspaceLabels(paths);
    return paths.map((value) => {
      const folder = labels.get(value);
      const name = folder?.name || tr("未记录目录");
      const suffix = exact && project === value && value ? tr("仅此目录") : folder?.hint;
      const label = suffix ? name + " · " + suffix : name;
      return { value, label, icon: <Icon name="folder" /> };
    });
  }, [data?.availableProjects, exact, project]);

  const wsLabels = useMemo(() => {
    const keys = new Set<string>();
    for (const s of data?.topSessions ?? []) if (s.workspace) keys.add(s.workspace);
    for (const s of data?.topTurnSessions ?? []) if (s.workspace) keys.add(s.workspace);
    return workspaceLabels([...keys]);
  }, [data?.topSessions, data?.topTurnSessions]);

  const { modelColors, topModels } = useMemo(() => {
    const colors: Record<string, string> = {};
    const named = (data?.models ?? []).filter((g) => g.key !== "" && (sum(g.tokens) > 0 || g.turns > 0 || g.toolCalls > 0));
    const limit = named.length > MAX_MODEL_SERIES ? MAX_MODEL_SERIES - 1 : MAX_MODEL_SERIES;
    const top = new Set<string>();
    named.slice(0, limit).forEach((g, i) => {
      colors[g.key] = modelPalette[i % modelPalette.length]!;
      top.add(g.key);
    });
    return { modelColors: colors, topModels: top };
  }, [data?.models]);

  return (
    <div className="stats">
      <div className="stats-inner">
        <div className="stats-head">
          <h2>{tr("统计")}</h2>
          <div className="seg" role="radiogroup" aria-label={tr("时间范围")}>
            {typeof range === "object" && (
              <button role="radio" aria-checked="true" className="on">{windowLabel(since, until)}</button>
            )}
            {RANGES.map((r) => (
              <button key={r.key} role="radio" aria-checked={range === r.key} className={range === r.key ? "on" : ""} onClick={() => chooseRange(r.key)}>
                {r.label}
              </button>
            ))}
          </div>
          <div className="stats-filters">
            {availableAgents.length > 0 && (
              <MultiSelect
                label="Agent"
                selected={selectedAgents}
                onChange={setSelectedAgents}
                options={availableAgents.map((a) => ({ value: a, label: agentName(a), icon: <AgentIcon agent={a} /> }))}
              />
            )}
            {availableModels.length > 0 && (
              <MultiSelect
                label={tr("模型")}
                selected={selectedModels}
                onChange={setSelectedModels}
                searchable={availableModels.length > 6}
                options={availableModels.map((m) => ({
                  value: m.key,
                  label: modelLabel(m.key),
                  hint:
                    sum(m.tokens) > 0
                      ? m.cost > 0
                        ? `${compact(sum(m.tokens))} · ${usd(m.cost)}`
                        : compact(sum(m.tokens))
                      : tr("{0}轮", count(m.turns)),
                }))}
              />
            )}
            {availableHosts.length > 1 && (
              <MultiSelect
                label={tr("机器")}
                selected={selectedHosts}
                onChange={setSelectedHosts}
                options={availableHosts.map((h) => ({ value: h, label: hostName(h) }))}
              />
            )}
            {(projects.length > 0 || project !== null) && (
              <MultiSelect
                label={tr("项目")}
                selected={project === null ? [] : [project]}
                onChange={([value]) => {
                  setProject(value ?? null);
                  setExact(value === "");
                }}
                options={projects}
                searchable
                single
              />
            )}
            {hasFilters && (
              <button
                className="ghost-btn"
                onClick={() => {
                  setSelectedAgents([]);
                  setSelectedModels([]);
                  setSelectedHosts([]);
                  setProject(null);
                  setExact(false);
                }}
              >
                {tr("重置筛选")}
              </button>
            )}
          </div>
        </div>
        {range === "custom" && (
          <div className="custom-range" aria-label={tr("自定义时间范围")}>
            <label className="custom-days">
              <span>{tr("最近")}</span>
              <input
                type="number"
                min={1}
                max={3650}
                value={customDaysDraft}
                onChange={(e) => applyCustomDays(e.target.value)}
                onBlur={() => setCustomDaysDraft(String(effectiveCustomDays))}
                aria-label={tr("自定义天数")}
              />
              <span>{tr("天")}</span>
            </label>
            <span className="custom-sep">{tr("或")}</span>
            <div className="custom-dates">
              <input
                type="date"
                value={effectiveStart}
                max={today}
                onChange={(e) => applyCustomDates(e.target.value, effectiveEnd)}
                aria-label={tr("起始日期")}
              />
              <span>–</span>
              <input
                type="date"
                value={effectiveEnd}
                max={today}
                onChange={(e) => applyCustomDates(effectiveStart, e.target.value)}
                aria-label={tr("结束日期")}
              />
            </div>
          </div>
        )}
        {error && <div className="msg error">{error}</div>}
        {data && (
          <div className={loading ? "stats-body loading" : "stats-body"}>
            <Overview data={data} since={since} until={until} />
            <section className="card">
              <div className="card-head">
                <div>
                  <h3>
                    {trendMetric === "tokens"
                      ? tr("Token 用量趋势")
                      : trendMetric === "cost"
                        ? tr("API 等效费用趋势")
                        : trendMetric === "turns"
                          ? tr("消息趋势")
                          : tr("工具调用趋势")}
                  </h3>
                  <p className="sub">
                    {data.hours.length > 0 ? tr("按小时") : tr("按时间")}
                    {trendMetric === "tokens" ? tr("（含缓存读写）") : trendMetric === "cost" ? tr("（USD 估算）") : ""}{tr("按{0}叠加，点击柱子查看该时段会话", groupBy === "model" ? tr("模型") : "agent")}
                  </p>
                </div>
                <div className="card-actions">
                  <div className="seg" role="radiogroup" aria-label={tr("趋势指标")}>
                    {(
                      [
                        ["tokens", "Tokens"],
                        ["cost", tr("费用")],
                        ["turns", tr("消息")],
                        ["tools", tr("工具调用")],
                      ] as const
                    ).map(([m, label]) => (
                      <button key={m} role="radio" aria-checked={trendMetric === m} className={trendMetric === m ? "on" : ""} onClick={() => chooseMetric(m)}>
                        {label}
                      </button>
                    ))}
                  </div>
                  <div className="seg" role="radiogroup" aria-label={tr("统计维度")}>
                    {(
                      [
                        ["agent", tr("按 Agent")],
                        ["model", tr("按模型")],
                      ] as const
                    ).map(([m, label]) => (
                      <button key={m} role="radio" aria-checked={groupBy === m} className={groupBy === m ? "on" : ""} onClick={() => chooseGroup(m)}>
                        {label}
                      </button>
                    ))}
                  </div>
                </div>
              </div>
              <ActivityTrend
                days={data.days}
                hours={data.hours}
                since={since}
                until={until}
                metric={trendMetric}
                mode={groupBy}
                modelColors={modelColors}
                topModels={topModels}
                onPick={(s, u) => onDrill({ ...scope, since: s, until: u })}
              />
            </section>
            <section className="card">
              <HeatmapCard
                days={data.days}
                onPick={(d) => {
                  const start = parseDay(d.day);
                  onDrill({ ...scope, since: start.getTime(), until: addDays(start, 1).getTime() });
                }}
              />
            </section>
            <div className="stats-cols">
              <ScheduleCard schedule={data.schedule} />
              <BehaviorCard data={data} />
            </div>
            <div className="stats-cols">
              <div className="stats-stack">
                <TopSessionsCard
                  byCost={data.topCostSessions}
                  byTokens={data.topSessions}
                  byTurns={data.topTurnSessions}
                  wsLabels={wsLabels}
                  onOpen={(s) => onOpenSession(s.id, s.subagent !== "", scope)}
                />
                {data.hosts.length > 1 && (
                  <Ranking title={tr("机器")} groups={data.hosts} name={(g) => hostName(g.key)} onPick={(g) => onDrill({ ...scope, hosts: [g.key] })} />
                )}
              </div>
              <div className="stats-stack">
                <Ranking
                  title={tr("模型")}
                  groups={data.models}
                  metric="tokens"
                  name={(g) => modelLabel(g.key)}
                  hint={(g) => {
                    const cr = cacheRate(g.tokens);
                    return cr !== null ? tr("缓存 {0}%", cr) : undefined;
                  }}
                  color={(g) => (g.key ? modelColors[g.key] ?? "var(--muted)" : "var(--muted)")}
                  onPick={(g) => g.key && onDrill({ ...scope, models: [g.key], subagents: g.sessions === 0 })}
                  canPick={(g) => g.key !== ""}
                />
                <Ranking
                  title="Agent"
                  groups={data.agents}
                  name={(g) => agentName(g.key)}
                  hint={(g) => {
                    const parts: string[] = [];
                    if (g.turns > 0 && g.toolCalls > 0) parts.push(tr("{0} 工具/轮", (g.toolCalls / g.turns).toFixed(1)));
                    const cr = cacheRate(g.tokens);
                    if (cr !== null) parts.push(tr("缓存 {0}%", cr));
                    return parts.join(" · ") || undefined;
                  }}
                  color={(g) => agentColors[g.key]}
                  icon={(g) => <AgentIcon agent={g.key} />}
                  onPick={(g) => onDrill({ ...scope, agents: [g.key], subagents: g.sessions === 0 })}
                />
              </div>
            </div>
            <ProjectStats
              projects={data.projects}
              onPick={(g) => onDrill({
                ...scope, hosts: g.host ? [g.host] : selectedHosts,
                workspace: g.key, exactWorkspace: true, subagents: g.sessions === 0,
              })}
            />
          </div>
        )}
        {data && (
            <p className="stats-note">
              {tr("子会话（agent 自己启动的审查、子任务）的消息不计入消息数和会话数，token、工具调用和费用计入。费用按各模型官方 API 历史单价与 Fast/Flex 档位估算（USD），未记录档位的旧日志按标准单价计。")}
              {data.unpricedModels.length > 0 && " " + tr("当前有 {0} 个模型未匹配单价（{1}{2}），可在设置中更新价格表或自定义。", data.unpricedModels.length, data.unpricedModels.slice(0, 3).join(displayLocale === "en-US" ? ", " : "、"), data.unpricedModels.length > 3 ? " " + tr("等") : "")}
            </p>
        )}
      </div>
    </div>
  );
}

const projectColumns = [
  ["sessions", tr("会话")],
  ["turns", tr("消息")],
  ["toolCalls", tr("工具调用")],
  ["tokens", "Tokens"],
  ["cost", tr("费用")],
] as const;
type ProjectMetric = (typeof projectColumns)[number][0];

function ProjectStats({ projects, onPick }: { projects: Group[]; onPick: (g: Group) => void }) {
  const [query, setQuery] = useState("");
  const [expanded, setExpanded] = useState(false);
  const limit = 12;
  const [sort, setSort] = useState<{ key: ProjectMetric; desc: boolean }>({ key: "tokens", desc: true });
  const rows = useMemo(() => {
    const search = query.trim().toLowerCase();
    const value = (g: Group) => sort.key === "tokens" ? sum(g.tokens) : g[sort.key];
    return projects
      .filter((g) => [g.key || tr("未记录目录"), hostName(g.host ?? ""), g.host].some((s) => s?.toLowerCase().includes(search)))
      .sort((a, b) => sort.desc ? value(b) - value(a) : value(a) - value(b));
  }, [projects, query, sort]);

  return (
    <section className="card project-stats">
      <div className="card-head">
        <div>
          <h3>{tr("项目用量排行")}</h3>
          <p className="sub">{tr("按机器和工作目录分别统计，点击项目查看会话。")}</p>
        </div>
        <input className="ws-filter" type="search" spellCheck={false} value={query} onChange={(e) => setQuery(e.target.value)}
          aria-label={tr("搜索项目、路径或机器")} placeholder={tr("搜索项目、路径或机器")} />
      </div>
      {rows.length === 0 ? (
        <div className="chart-empty">{projects.length ? tr("没有匹配项") : tr("没有记录")}</div>
      ) : (
        <div className="project-list">
          <table className="rank">
            <thead>
              <tr>
                <th>{tr("项目")}</th>
                {projectColumns.map(([key, label]) => (
                  <th key={key} aria-sort={sort.key === key ? (sort.desc ? "descending" : "ascending") : "none"}>
                    <button onClick={() => setSort({ key, desc: sort.key !== key || !sort.desc })}>
                      {label}{sort.key === key && (sort.desc ? " ↓" : " ↑")}
                    </button>
                  </th>
                ))}
              </tr>
            </thead>
            <tbody>
              {(expanded ? rows : rows.slice(0, limit)).map((g) => {
                const path = g.key || tr("未记录目录");
                const host = hostName(g.host ?? "");
                return (
                  <tr key={JSON.stringify([g.host, g.key])} onClick={() => onPick(g)} title={tr("{0} · 点击查看这些会话", `${host} · ${path}`)}>
                    <td className="project-name">
                      <button>
                        <strong>{projectName(g.key) || path}</strong>
                        <span>{host} · {path}</span>
                      </button>
                    </td>
                    <td>{count(g.sessions)}</td>
                    <td>{count(g.turns)}</td>
                    <td>{count(g.toolCalls)}</td>
                    <td>{count(sum(g.tokens))}</td>
                    <td>{g.cost > 0 ? usd(g.cost) : "—"}</td>
                  </tr>
                );
              })}
            </tbody>
          </table>
          {rows.length > limit && (
            <button className="ghost-btn" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
              {expanded ? tr("收起") : tr("展开全部 ({0})", count(rows.length))}
            </button>
          )}
        </div>
      )}
    </section>
  );
}

interface MultiOption {
  value: string;
  label: string;
  color?: string;
  icon?: ReactNode;
  hint?: string;
}

function MultiSelect({
  label,
  options,
  selected,
  onChange,
  searchable = false,
  single = false,
}: {
  label: string;
  options: MultiOption[];
  selected: string[];
  onChange: (next: string[]) => void;
  searchable?: boolean;
  single?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [q, setQ] = useState("");
  const root = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (!open) return;
    const onDown = (e: PointerEvent) => {
      if (!root.current?.contains(e.target as Node)) setOpen(false);
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setOpen(false);
    };
    document.addEventListener("pointerdown", onDown);
    document.addEventListener("keydown", onKey);
    return () => {
      document.removeEventListener("pointerdown", onDown);
      document.removeEventListener("keydown", onKey);
    };
  }, [open]);

  const toggle = (val: string) => {
    onChange(selected.includes(val) ? selected.filter((x) => x !== val) : single ? [val] : [...selected, val]);
    if (single) setOpen(false);
  };
  const visible = useMemo(() => {
    const s = q.trim().toLowerCase();
    if (!s) return options;
    return options.filter((o) => o.label.toLowerCase().includes(s) || o.value.toLowerCase().includes(s));
  }, [options, q]);

  const first = selected.length === 1 ? options.find((o) => o.value === selected[0]) : undefined;
  const buttonText =
    selected.length === 0 ? tr("全部{0}", label) : selected.length === 1 ? (first?.label ?? selected[0]!) : `${label} · ${selected.length}`;

  return (
    <div className="filter-drop" ref={root}>
      <button
        type="button"
        className={`filter-pill${selected.length > 0 ? " active" : ""}`}
        aria-expanded={open}
        title={single ? first?.value : undefined}
        aria-haspopup="dialog"
        onClick={() => {
          setOpen((v) => !v);
          setQ("");
        }}
      >
        {first?.icon ?? (first?.color && <i className="dot" style={{ background: first.color }} />)}
        <span className="filter-pill-text">{buttonText}</span>
        <span className="filter-caret" aria-hidden="true">
          ▾
        </span>
      </button>
      {open && (
        <div className="filter-menu" role="dialog" aria-label={tr("筛选{0}", label)}>
          {searchable && (
            <input
              className="ws-filter"
              type="search"
              value={q}
              onChange={(e) => setQ(e.target.value)}
              placeholder={tr("搜索{0}…", label)}
              aria-label={tr("搜索{0}", label)}
              autoFocus
              spellCheck={false}
            />
          )}
          {selected.length > 0 && (
            <div className="filter-menu-head">
              <span>{tr("已选 {0} 项", selected.length)}</span>
              <button type="button" className="ghost-btn xs" onClick={() => onChange([])}>
                {tr("清空")}
              </button>
            </div>
          )}
          <div className="filter-list">
            {visible.length === 0 ? (
              <div className="filter-empty">{tr("没有匹配项")}</div>
            ) : (
              visible.map((o) => {
                const on = selected.includes(o.value);
                return (
                  <label key={o.value} className={`filter-opt${on ? " on" : ""}`} title={single ? o.value || o.label : o.label}>
                    <input className="sr-only" type="checkbox" checked={on} onChange={() => toggle(o.value)} />
                    <span className={`facet-box${on ? " on" : ""}`} aria-hidden="true">
                      {on && <Icon name="check" />}
                    </span>
                    {o.icon ?? (o.color && <i className="dot" style={{ background: o.color }} />)}
                    <span className="filter-opt-label">{o.label}</span>
                    {o.hint && <em>{o.hint}</em>}
                  </label>
                );
              })
            )}
          </div>
        </div>
      )}
    </div>
  );
}

function streaks(days: Day[]): { current: number; longest: number; peak: Day | null } {
  let longest = 0;
  let run = 0;
  let peak: Day | null = null;
  for (const d of days) {
    if (d.turns > 0) {
      run++;
      if (run > longest) longest = run;
      if (!peak || d.turns > peak.turns) peak = d;
    } else {
      run = 0;
    }
  }
  let current = 0;
  let i = days.length - 1;
  if (i >= 0 && days[i]!.turns === 0) i--; // Allow active streak through yesterday before today's first message.
  for (; i >= 0 && days[i]!.turns > 0; i--) current++;
  return { current, longest, peak };
}

function Overview({ data, since, until }: { data: Stats; since: number; until: number }) {
  const t = data.total;
  const all = sum(t.tokens);
  const totalIn = t.tokens.input + t.tokens.cacheRead + t.tokens.cacheWrite;
  const cr = cacheRate(t.tokens);

  const inRange = data.days.filter((d) => {
    const ms = parseDay(d.day).getTime();
    return (!since || ms >= since) && (!until || ms < until);
  });
  const first = since ? 0 : inRange.findIndex((d) => d.sessions > 0 || d.agents.length > 0);
  const span = since ? inRange : inRange.slice(Math.max(first, 0));
  const activeDays = span.filter((d) => d.turns > 0).length;
  const { longest } = streaks(span);

  const hourly = data.hours.length > 0;
  const activeHours = hourly ? data.hours.filter((h) => h.turns > 0 || h.toolCalls > 0 || h.agents.some((a) => sum(a.tokens) > 0)).length : 0;

  return (
    <div className="tiles">
      <Tile
        label={tr("会话")}
        value={count(t.sessions)}
        sub={
          data.subagents.sessions > 0
            ? tr("另有 {0} 个子会话", count(data.subagents.sessions))
            : activeDays > 0
              ? tr("活跃日均 {0} 个", (t.sessions / activeDays).toFixed(1))
              : undefined
        }
      />
      <Tile
        label={tr("你发出的消息")}
        value={count(t.turns)}
        sub={t.sessions > 0 ? tr("每会话平均 {0} 轮", (t.turns / t.sessions).toFixed(1)) : undefined}
      />
      <Tile
        label={tr("工具调用")}
        value={count(t.toolCalls)}
        sub={t.turns > 0 ? tr("每轮提问触发 {0} 次", (t.toolCalls / t.turns).toFixed(1)) : undefined}
      />
      <Tile
        label="Tokens"
        value={compact(all)}
        sub={
          all
            ? tr("{0}输出 {1}", cr !== null ? tr("缓存命中 {0}% ·", cr) + " " : "", compact(t.tokens.output))
            : totalIn > 0
              ? tr("新输入 {0}", compact(t.tokens.input))
              : undefined
        }
      />
      <Tile
        label={tr("API 等效费用")}
        value={usd(t.cost)}
        sub={
          t.cacheSaved > 0
            ? tr("缓存省下 {0}{1}", usd(t.cacheSaved), t.turns > 0 ? " " + tr("· 单轮 {0}", usd(t.cost / t.turns)) : "")
            : t.cost > 0 && t.turns > 0
              ? tr("单轮均值 {0}", usd(t.cost / t.turns))
              : tr("按官方 API 标准单价估算")
        }
      />
      {hourly ? (
        <Tile label={tr("活跃时段")} value={tr("{0} 小时", count(activeHours))} sub={tr("共 {0} 小时", count(data.hours.length))} />
      ) : (
        <Tile
          label={tr("活跃天数")}
          value={tr("{0} 天", count(activeDays))}
          sub={tr("共 {0} 天{1}", count(span.length), longest > 1 ? " " + tr("· 最长连续 {0} 天", count(longest)) : "")}
        />
      )}
    </div>
  );
}

function Tile({ label, value, sub }: { label: string; value: string; sub?: string }) {
  return (
    <div className="tile">
      <div className="tile-label">{label}</div>
      <div className="tile-value num">{value}</div>
      {sub && <div className="tile-sub">{sub}</div>}
    </div>
  );
}

interface TipRow {
  value: string;
  label: string;
  color?: string;
}
interface Tip {
  x: number;
  y: number;
  title: string;
  rows: TipRow[];
  note?: string;
}

/** One tooltip; React escapes the text, so names from sessions stay text. */
function Tooltip({ tip, width }: { tip: Tip | null; width: number }) {
  if (!tip) return null;
  const left = tip.x + 250 > width ? Math.max(0, tip.x - 262) : tip.x + 12;
  return (
    <div className="tip" style={{ left, top: tip.y + 12 }} role="status">
      <div className="tip-title">{tip.title}</div>
      {tip.rows.map((r, i) => (
        <div key={i} className="tip-row">
          {r.color && <i className="tip-key" style={{ background: r.color }} />}
          <strong>{r.value}</strong>
          <span>{r.label}</span>
        </div>
      ))}
      {tip.note && <div className="tip-note">{tip.note}</div>}
    </div>
  );
}

function useWidth<T extends HTMLElement>() {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    const ro = new ResizeObserver(([e]) => e && setWidth(Math.floor(e.contentRect.width)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return [ref, width] as const;
}

const WEEKS = 53;

function HeatmapCard({ days, onPick }: { days: Day[]; onPick: (d: Day) => void }) {
  const [box, width] = useWidth<HTMLDivElement>();
  const [tip, setTip] = useState<Tip | null>(null);
  const { cells, months, cuts, current, longest, peak } = useMemo(() => {
    const byKey = new Map(days.map((d) => [d.day, d]));
    const end = days.at(-1);
    const today = end ? parseDay(end.day) : new Date();
    const start = addDays(today, -((today.getDay() + 6) % 7) - (WEEKS - 1) * 7);
    const cells: { col: number; row: number; date: Date; day: Day }[] = [];
    for (let i = 0; i < WEEKS * 7; i++) {
      const date = addDays(start, i);
      if (date > today) break;
      const day = byKey.get(dayKey(date)) ?? { day: dayKey(date), sessions: 0, turns: 0, toolCalls: 0, agents: [], models: [] };
      cells.push({ col: Math.floor(i / 7), row: i % 7, date, day });
    }
    const months: { col: number; text: string }[] = [];
    let last = -1;
    for (let col = 0; col < WEEKS; col++) {
      const d = addDays(start, col * 7);
      if (d.getMonth() === last) continue;
      last = d.getMonth();
      const prev = months.at(-1);
      if (prev && col - prev.col < 3) continue;
      months.push({ col, text: d.getMonth() === 0 ? `${d.getFullYear()}` : monthName.format(d) });
    }
    const vals = cells.map((c) => c.day.turns).filter((v) => v > 0).sort((a, b) => a - b);
    const q = (p: number) => vals[Math.min(vals.length - 1, Math.floor(p * vals.length))] ?? 0;
    const st = streaks(cells.map((c) => c.day));
    return { cells, months, cuts: [q(0.25), q(0.5), q(0.75)] as const, ...st };
  }, [days]);
  const level = (v: number) => (v <= 0 ? 0 : v <= cuts[0] ? 1 : v <= cuts[1] ? 2 : v <= cuts[2] ? 3 : 4);
  const left = displayLocale === "en-US" ? 36 : 22;
  const top = 18;
  const pitch = Math.max(13, Math.min(18, Math.floor((width - left) / WEEKS)));
  const cell = pitch - 3;

  const show = (e: React.PointerEvent<SVGSVGElement>) => {
    const c = cells[Number((e.target as SVGElement).dataset?.i ?? -1)];
    if (!c) return setTip(null);
    const rect = box.current!.getBoundingClientRect();
    const tok = c.day.agents.reduce((n, g) => n + sum(g.tokens), 0);
    setTip({
      x: e.clientX - rect.left,
      y: e.clientY - rect.top,
      title: dayLabel(c.date),
      rows:
        c.day.sessions || tok || c.day.toolCalls
          ? [
              { value: count(c.day.turns), label: tr("条消息") },
              { value: count(c.day.sessions), label: tr("个会话") },
              ...(c.day.toolCalls ? [{ value: count(c.day.toolCalls), label: tr("次工具调用") }] : []),
              ...(tok ? [{ value: compact(tok), label: "tokens" }] : []),
            ]
          : [{ value: "", label: tr("没有活动") }],
    });
  };

  return (
    <>
      <div className="card-head">
        <div>
          <h3>{tr("全年活跃度")}</h3>
          <p className="sub">{tr("过去一年每天你发出的消息，点一天看当天的会话")}</p>
        </div>
        <div className="insight-pills">
          {current > 0 && <span className="chip">{tr("当前连续 {0} 天", count(current))}</span>}
          {longest > 0 && <span className="chip">{tr("最长连续 {0} 天", count(longest))}</span>}
          {peak && (
            <span className="chip">
              {tr("最忙一天 {0}月{1}日（{2} 条）", parseDay(peak.day).getMonth() + 1, parseDay(peak.day).getDate(), count(peak.turns))}
            </span>
          )}
        </div>
      </div>
      <div className="heat" ref={box}>
        <div className="heat-scroll">
          <svg
            width={left + WEEKS * pitch}
            height={top + 7 * pitch}
            onPointerMove={show}
            onPointerLeave={() => setTip(null)}
            onClick={(e) => {
              const c = cells[Number((e.target as SVGElement).dataset?.i ?? -1)];
              if (c) onPick(c.day);
            }}
            role="img"
            aria-label={tr("过去一年每天的消息数")}
          >
            {months.map((m) => (
              <text key={m.col} x={left + m.col * pitch} y={11} className="axis-text">
                {m.text}
              </text>
            ))}
            {[0, 2, 4].map((r) => (
              <text key={r} x={left - 6} y={top + r * pitch + cell - 2} textAnchor="end" className="axis-text">
                {WEEKDAYS[r]}
              </text>
            ))}
            {cells.map((c, i) => (
              <rect
                key={i}
                data-i={i}
                x={left + c.col * pitch}
                y={top + c.row * pitch}
                width={cell}
                height={cell}
                rx={2}
                style={{ fill: `var(--heat-${level(c.day.turns)})` }}
              />
            ))}
          </svg>
        </div>
        <div className="heat-legend">
          <span>{tr("少")}</span>
          {[0, 1, 2, 3, 4].map((l) => (
            <i key={l} style={{ background: `var(--heat-${l})` }} />
          ))}
          <span>{tr("多")}</span>
        </div>
        <Tooltip tip={tip} width={width} />
      </div>
    </>
  );
}

interface SeriesVal {
  tokens: Tokens;
  cost: number;
  saved: number;
  turns: number;
  tools: number;
}
const zeroVal: SeriesVal = { tokens: noTokens, cost: 0, saved: 0, turns: 0, tools: 0 };
const addVal = (a: SeriesVal, b: SeriesVal): SeriesVal => ({
  tokens: addTokens(a.tokens, b.tokens),
  cost: a.cost + b.cost,
  saved: a.saved + b.saved,
  turns: a.turns + b.turns,
  tools: a.tools + b.tools,
});
const metricOf = (v: SeriesVal, m: TrendMetric) => (m === "tokens" ? sum(v.tokens) : m === "cost" ? v.cost : m === "turns" ? v.turns : v.tools);
const formatMetric = (v: number, m: TrendMetric, precise = false) => (m === "tokens" ? compact(v) : m === "cost" ? usd(v, precise) : count(v));

interface Period {
  label: string;
  long: string;
  since: number;
  until: number;
  turns: number;
  tools: number;
  series: Map<string, SeriesVal>;
  total: SeriesVal;
}

function buildHourlyPeriods(hours: Hour[], mode: TrendMode, topModels: Set<string>, bucketOther: boolean): Period[] {
  let prevDay = "";
  return hours.map((h) => {
    const dt = new Date(h.hour);
    const dk = dayKey(dt);
    const hh = pad(dt.getHours());
    const label = prevDay && dk !== prevDay ? `${dt.getMonth() + 1}/${dt.getDate()} ${hh}:00` : `${hh}:00`;
    prevDay = dk;
    const long = tr("{0}月{1}日 {2}:00–{3}:59", dt.getMonth() + 1, dt.getDate(), hh, hh);
    const p: Period = {
      label,
      long,
      since: h.hour,
      until: h.hour + 3600_000,
      turns: h.turns,
      tools: h.toolCalls,
      series: new Map(),
      total: zeroVal,
    };
    const list = mode === "model" ? h.models : h.agents;
    for (const g of list) {
      let sKey = g.key;
      if (mode === "model") {
        if (!sKey) sKey = UNKNOWN_MODEL;
        else if (bucketOther && !topModels.has(sKey)) sKey = OTHER_MODELS;
      }
      const v: SeriesVal = { tokens: g.tokens, cost: g.cost, saved: g.cacheSaved, turns: g.turns, tools: g.toolCalls };
      p.series.set(sKey, addVal(p.series.get(sKey) ?? zeroVal, v));
      p.total = addVal(p.total, v);
    }
    return p;
  });
}

function buildDayPeriods(days: Day[], mode: TrendMode, topModels: Set<string>, bucketOther: boolean): Period[] {
  const unit = days.length <= 92 ? "day" : days.length <= 731 ? "week" : "month";
  const out: Period[] = [];
  let key = "";
  for (const d of days) {
    const date = parseDay(d.day);
    let k: string, label: string, long: string, pSince: number, pUntil: number;
    if (unit === "day") {
      k = d.day;
      label = `${date.getMonth() + 1}/${date.getDate()}`;
      long = dayLabel(date);
      pSince = date.getTime();
      pUntil = addDays(date, 1).getTime();
    } else if (unit === "week") {
      const mon = addDays(date, -((date.getDay() + 6) % 7));
      k = dayKey(mon);
      label = `${mon.getMonth() + 1}/${mon.getDate()}`;
      long = tr("{0}月{1}日起的一周", mon.getMonth() + 1, mon.getDate());
      pSince = mon.getTime();
      pUntil = addDays(mon, 7).getTime();
    } else {
      k = `${date.getFullYear()}-${date.getMonth()}`;
      label = date.getMonth() === 0 ? `${date.getFullYear()}` : monthName.format(date);
      long = tr("{0}年{1}月", date.getFullYear(), date.getMonth() + 1);
      pSince = new Date(date.getFullYear(), date.getMonth(), 1).getTime();
      pUntil = new Date(date.getFullYear(), date.getMonth() + 1, 1).getTime();
    }
    let p = out[out.length - 1];
    if (!p || k !== key) {
      p = { label, long, since: pSince, until: pUntil, turns: 0, tools: 0, series: new Map(), total: zeroVal };
      out.push(p);
      key = k;
    }
    p.turns += d.turns;
    p.tools += d.toolCalls;
    const list = mode === "model" ? d.models : d.agents;
    for (const g of list) {
      let sKey = g.key;
      if (mode === "model") {
        if (!sKey) sKey = UNKNOWN_MODEL;
        else if (bucketOther && !topModels.has(sKey)) sKey = OTHER_MODELS;
      }
      const v: SeriesVal = { tokens: g.tokens, cost: g.cost, saved: g.cacheSaved, turns: g.turns, tools: g.toolCalls };
      p.series.set(sKey, addVal(p.series.get(sKey) ?? zeroVal, v));
      p.total = addVal(p.total, v);
    }
  }
  return out;
}

/** A round step for about n gridlines up to max. */
function niceStep(max: number, n = 3): number {
  const raw = max / n;
  const mag = 10 ** Math.floor(Math.log10(raw));
  const f = raw / mag;
  return (f <= 1 ? 1 : f <= 2 ? 2 : f <= 5 ? 5 : 10) * mag;
}

function ActivityTrend({
  days,
  hours,
  since,
  until,
  metric,
  mode,
  modelColors,
  topModels,
  onPick,
}: {
  days: Day[];
  hours: Hour[];
  since: number;
  until: number;
  metric: TrendMetric;
  mode: TrendMode;
  modelColors: Record<string, string>;
  topModels: Set<string>;
  onPick: (since: number, until: number) => void;
}) {
  const [box, width] = useWidth<HTMLDivElement>();
  const [tip, setTip] = useState<Tip | null>(null);
  const [hover, setHover] = useState(-1);
  const { ps, series } = useMemo(() => {
    const distinctNamed = new Set<string>();
    const collectModels = (list: Group[]) => {
      for (const g of list) {
        if (g.key && (sum(g.tokens) > 0 || g.turns > 0 || g.toolCalls > 0)) distinctNamed.add(g.key);
      }
    };
    let ps: Period[];
    if (hours.length > 0) {
      if (mode === "model") for (const h of hours) collectModels(h.models);
      const bucketOther = mode === "model" && distinctNamed.size > MAX_MODEL_SERIES;
      ps = buildHourlyPeriods(hours, mode, topModels, bucketOther);
    } else {
      let inRange = days.filter((d) => {
        const ms = parseDay(d.day).getTime();
        return (!since || ms >= since) && (!until || ms < until);
      });
      if (!since) {
        const first = inRange.findIndex((d) => (mode === "model" ? d.models.length > 0 : d.agents.length > 0));
        inRange = first < 0 ? [] : inRange.slice(first);
      }
      if (mode === "model") for (const d of inRange) collectModels(d.models);
      const bucketOther = mode === "model" && distinctNamed.size > MAX_MODEL_SERIES;
      ps = buildDayPeriods(inRange, mode, topModels, bucketOther);
    }
    const totals = new Map<string, number>();
    ps.forEach((p) =>
      p.series.forEach((v, name) => {
        const n = metricOf(v, metric);
        if (n > 0) totals.set(name, (totals.get(name) ?? 0) + n);
      }),
    );
    const names = [...totals.keys()];
    if (mode === "agent") {
      names.sort(byAgentOrder);
    } else {
      const tail = (s: string) => (s === OTHER_MODELS ? 1 : s === UNKNOWN_MODEL ? 2 : 0);
      names.sort((a, b) => tail(a) - tail(b) || (totals.get(b) ?? 0) - (totals.get(a) ?? 0) || a.localeCompare(b));
    }
    return { ps, series: names };
  }, [days, hours, since, until, metric, mode, topModels]);

  const seriesColor = (name: string) => {
    if (mode === "agent") return agentColors[name] ?? "var(--muted)";
    if (name === OTHER_MODELS || name === UNKNOWN_MODEL) return "var(--muted)";
    return modelColors[name] ?? "var(--muted)";
  };

  const max = Math.max(0, ...ps.map((p) => metricOf(p.total, metric)));
  if (!max)
    return (
      <div className="trend" ref={box}>
        <div className="chart-empty">
          {tr("这段时间没有记录到{0}", metric === "tokens" ? " " + tr("token 用量") : metric === "cost" ? tr("可计价费用") : metric === "turns" ? tr("消息") : tr("工具调用"))}
        </div>
      </div>
    );

  const H = 180;
  const m = { left: 48, right: 8, top: 8, bottom: 22 };
  const W = Math.max(width, 320);
  const plotW = W - m.left - m.right;
  const step = niceStep(max);
  const yTop = Math.ceil(max / step) * step;
  const y = (v: number) => m.top + H - (v / yTop) * H;
  const band = plotW / ps.length;
  const barW = Math.max(1, Math.min(24, band * 0.66));
  const gap = barW >= 3 ? 2 : 0;
  const every = Math.max(1, Math.ceil(ps.length / Math.max(1, Math.floor(plotW / 68))));

  const show = (e: React.PointerEvent<SVGSVGElement>) => {
    const rect = box.current!.getBoundingClientRect();
    const svgRect = e.currentTarget.getBoundingClientRect();
    const i = Math.floor((e.clientX - svgRect.left - m.left) / band);
    const p = ps[i];
    if (!p) {
      setHover(-1);
      return setTip(null);
    }
    setHover(i);
    const rows: TipRow[] = series
      .filter((s) => p.series.has(s) && metricOf(p.series.get(s)!, metric) > 0)
      .map((s) => ({ value: formatMetric(metricOf(p.series.get(s)!, metric), metric, true), label: mode === "agent" ? agentName(s) : s, color: seriesColor(s) }));
    if (rows.length > 1) rows.push({ value: formatMetric(metricOf(p.total, metric), metric, true), label: tr("合计") });
    const t = p.total.tokens;
    const note =
      metric === "tokens" && sum(t)
        ? tr("新输入 {0} · 缓存读 {1} · 缓存写 {2} · 输出 {3}{4}", compact(t.input), compact(t.cacheRead), compact(t.cacheWrite), compact(t.output), p.total.cost > 0 ? " " + tr("· 约 {0}", usd(p.total.cost, true)) : "")
        : metric === "cost" && p.total.cost > 0
          ? tr("Tokens {0}{1} · 消息 {2}", compact(sum(t)), p.total.saved > 0 ? " " + tr("· 缓存省 {0}", usd(p.total.saved)) : "", count(p.turns))
          : p.turns || p.tools || sum(t)
            ? tr("消息 {0} · 工具 {1} · Tokens {2}{3}", count(p.turns), count(p.tools), compact(sum(t)), p.total.cost > 0 ? ` · ${usd(p.total.cost)}` : "")
            : undefined;
    setTip({
      x: e.clientX - rect.left,
      y: e.clientY - rect.top,
      title: p.long,
      rows: rows.length ? rows : [{ value: "", label: tr("没有活动") }],
      note,
    });
  };

  return (
    <div className="trend" ref={box}>
      {series.length > 1 && (
        <div className="legend">
          {series.map((s) => (
            <span key={s}>
              <i style={{ background: seriesColor(s) }} />
              {mode === "agent" ? agentName(s) : s}
            </span>
          ))}
        </div>
      )}
      <svg
        width={W}
        height={m.top + H + m.bottom}
        className="trend-svg"
        onPointerMove={show}
        onPointerLeave={() => {
          setTip(null);
          setHover(-1);
        }}
        onClick={(e) => {
          const svgRect = e.currentTarget.getBoundingClientRect();
          const i = Math.floor((e.clientX - svgRect.left - m.left) / band);
          const p = ps[i];
          if (p && (metricOf(p.total, metric) > 0 || p.turns > 0)) onPick(p.since, p.until);
        }}
        role="img"
        aria-label={tr("每段时间的活动趋势，按{0}叠加；数据见下方表格", mode === "model" ? tr("模型") : " agent ")}
      >
        {Array.from({ length: Math.round(yTop / step) + 1 }, (_, k) => k * step).map((v) => (
          <g key={v}>
            <line x1={m.left} x2={W - m.right} y1={y(v)} y2={y(v)} className={v === 0 ? "axis-line" : "grid-line"} />
            <text x={m.left - 6} y={y(v) + 4} textAnchor="end" className="axis-text num">
              {formatMetric(v, metric)}
            </text>
          </g>
        ))}
        {hover >= 0 && <rect x={m.left + hover * band} y={m.top} width={band} height={H} className="band-hover" />}
        {ps.map((p, i) => {
          const x = m.left + i * band + (band - barW) / 2;
          let cum = 0;
          const segs = series.filter((s) => p.series.has(s) && metricOf(p.series.get(s)!, metric) > 0);
          return (
            <g key={i}>
              {segs.map((s, j) => {
                const v = metricOf(p.series.get(s)!, metric);
                const y0 = y(cum);
                cum += v;
                const y1 = y(cum);
                const bottom = y0 - (j > 0 ? gap : 0);
                const h = bottom - y1;
                if (h < 0.5) return null;
                const r = j === segs.length - 1 ? Math.min(4, barW / 2, h) : 0;
                return <path key={s} d={roundTop(x, y1, barW, h, r)} style={{ fill: seriesColor(s) }} />;
              })}
            </g>
          );
        })}
        {ps.map((p, i) =>
          i % every === 0 ? (
            <text key={i} x={m.left + i * band + band / 2} y={m.top + H + 16} textAnchor="middle" className="axis-text num">
              {p.label}
            </text>
          ) : null,
        )}
      </svg>
      <Tooltip tip={tip} width={width} />
      <details className="data-table">
        <summary>{tr("数据表")}</summary>
        <table>
          <thead>
            <tr>
              <th>{tr("时间")}</th>
              <th>{tr("消息")}</th>
              <th>{tr("工具")}</th>
              {series.map((s) => (
                <th key={s} title={s}>
                  {mode === "agent" ? agentName(s) : s}
                </th>
              ))}
              <th>{tr("合计")}</th>
            </tr>
          </thead>
          <tbody>
            {ps
              .map((p, i) => ({ p, i }))
              .reverse()
              .map(({ p, i }) => (
                <tr key={i}>
                  <td>{p.long}</td>
                  <td>{count(p.turns)}</td>
                  <td>{count(p.tools)}</td>
                  {series.map((s) => (
                    <td key={s}>{p.series.has(s) && metricOf(p.series.get(s)!, metric) > 0 ? formatMetric(metricOf(p.series.get(s)!, metric), metric) : ""}</td>
                  ))}
                  <td>{formatMetric(metricOf(p.total, metric), metric)}</td>
                </tr>
              ))}
          </tbody>
        </table>
      </details>
    </div>
  );
}

/** A bar rising from its baseline, with only its top corners rounded. */
function roundTop(x: number, y: number, w: number, h: number, r: number): string {
  if (r <= 0) return `M${x},${y}h${w}v${h}h${-w}Z`;
  return `M${x},${y + h}V${y + r}Q${x},${y} ${x + r},${y}H${x + w - r}Q${x + w},${y} ${x + w},${y + r}V${y + h}Z`;
}

function ScheduleCard({ schedule }: { schedule: HourCell[] }) {
  const [metric, setMetric] = useState<SchedMetric>("turns");
  const [box, width] = useWidth<HTMLDivElement>();
  const [tip, setTip] = useState<Tip | null>(null);

  const valOf = (c: HourCell) => (metric === "tokens" ? c.tokens : metric === "cost" ? c.cost : metric === "tools" ? c.toolCalls : c.turns);
  const fmt = (v: number, precise = false) => (metric === "tokens" ? compact(v) : metric === "cost" ? usd(v, precise) : count(v));

  const { grid, hourTotals, cuts, maxHour, totalVal, peakWindow, nightPct, weekendPct } = useMemo(() => {
    const grid: HourCell[][] = Array.from({ length: 7 }, (_, wd) =>
      Array.from({ length: 24 }, (_, hr) => ({ weekday: wd, hour: hr, turns: 0, toolCalls: 0, tokens: 0, cost: 0 })),
    );
    for (const c of schedule) {
      if (c.weekday >= 0 && c.weekday < 7 && c.hour >= 0 && c.hour < 24) {
        grid[c.weekday]![c.hour] = c;
      }
    }
    const hourTotals = new Array<number>(24).fill(0);
    const vals: number[] = [];
    let totalVal = 0;
    let nightVal = 0;
    let weekendVal = 0;
    for (let wd = 0; wd < 7; wd++) {
      for (let hr = 0; hr < 24; hr++) {
        const v = valOf(grid[wd]![hr]!);
        hourTotals[hr]! += v;
        totalVal += v;
        if (hr < 6) nightVal += v;
        if (wd >= 5) weekendVal += v;
        if (v > 0) vals.push(v);
      }
    }
    vals.sort((a, b) => a - b);
    const q = (p: number) => vals[Math.min(vals.length - 1, Math.floor(p * vals.length))] ?? 0;
    // Best 3-hour window (wrapping 24h)
    let bestStart = 0;
    let bestSum = -1;
    for (let h = 0; h < 24; h++) {
      const s = hourTotals[h]! + hourTotals[(h + 1) % 24]! + hourTotals[(h + 2) % 24]!;
      if (s > bestSum) {
        bestSum = s;
        bestStart = h;
      }
    }
    const peakWindow = bestSum > 0 ? `${pad(bestStart)}:00–${pad((bestStart + 3) % 24)}:00` : "";
    return {
      grid,
      hourTotals,
      cuts: [q(0.25), q(0.5), q(0.75)] as const,
      maxHour: Math.max(1, ...hourTotals),
      totalVal,
      peakWindow,
      nightPct: pct(nightVal, totalVal),
      weekendPct: pct(weekendVal, totalVal),
    };
  }, [schedule, metric]);

  const level = (v: number) => (v <= 0 ? 0 : v <= cuts[0] ? 1 : v <= cuts[1] ? 2 : v <= cuts[2] ? 3 : 4);
  const left = displayLocale === "en-US" ? 36 : 24;
  const barH = 26;
  const top = barH + 10;
  const availW = Math.max(240, (width || 460) - left - 6);
  const pitch = Math.max(11, Math.min(20, Math.floor(availW / 24)));
  const cell = pitch - 3;
  const svgW = left + 24 * pitch;
  const svgH = top + 7 * pitch + 18;

  const showCell = (e: React.PointerEvent<SVGSVGElement>) => {
    const t = e.target as SVGElement;
    const wd = Number(t.dataset?.wd ?? -1);
    const hr = Number(t.dataset?.hr ?? -1);
    if (wd < 0 || hr < 0) return setTip(null);
    const c = grid[wd]?.[hr];
    if (!c) return setTip(null);
    const rect = box.current!.getBoundingClientRect();
    const rows: TipRow[] =
      c.turns || c.toolCalls || c.tokens
        ? [
            { value: count(c.turns), label: tr("条消息") },
            { value: count(c.toolCalls), label: tr("次工具调用") },
            { value: compact(c.tokens), label: "tokens" },
            ...(c.cost > 0 ? [{ value: usd(c.cost, true), label: tr("等效费用") }] : []),
          ]
        : [{ value: "", label: tr("没有活动") }];
    setTip({
      x: e.clientX - rect.left,
      y: e.clientY - rect.top,
      title: tr("周{0} {1}:00–{2}:00", WEEKDAYS[wd], pad(hr), pad((hr + 1) % 24)),
      rows,
    });
  };

  return (
    <section className="card">
      <div className="card-head">
        <div>
          <h3>{tr("时段规律")}</h3>
          <p className="sub">{tr("按本机时区统计每周 7×24 小时分布")}</p>
        </div>
        <div className="seg" role="radiogroup" aria-label={tr("时段指标")}>
          {(
            [
              ["turns", tr("消息")],
              ["tokens", "Tokens"],
              ["cost", tr("费用")],
              ["tools", tr("工具调用")],
            ] as const
          ).map(([m, label]) => (
            <button key={m} role="radio" aria-checked={metric === m} className={metric === m ? "on" : ""} onClick={() => setMetric(m)}>
              {label}
            </button>
          ))}
        </div>
      </div>
      {totalVal === 0 ? (
        <div className="chart-empty">{tr("这段时间没有记录到时段分布")}</div>
      ) : (
        <div className="rhythm" ref={box}>
          <div className="insight-pills" style={{ marginBottom: 10 }}>
            {peakWindow && <span className="chip">{tr("高峰")} {peakWindow}</span>}
            <span className="chip">{tr("深夜 (00–06)")} {nightPct}%</span>
            <span className="chip">{tr("周末")} {weekendPct}%</span>
          </div>
          <div className="heat-scroll">
            <svg width={svgW} height={svgH} onPointerMove={showCell} onPointerLeave={() => setTip(null)} role="img" aria-label={tr("每周 7x24 小时活动分布")}>
              {/* Top hourly marginal mini-bars */}
              {hourTotals.map((v, hr) => {
                const h = v > 0 ? Math.max(2, (v / maxHour) * barH) : 0;
                return h > 0 ? (
                  <rect
                    key={`b-${hr}`}
                    x={left + hr * pitch}
                    y={barH - h}
                    width={cell}
                    height={h}
                    rx={1.5}
                    className="rhythm-bar"
                  />
                ) : null;
              })}
              {WEEKDAYS.map((w, wd) => (
                <text key={wd} x={left - 6} y={top + wd * pitch + cell - 2} textAnchor="end" className="axis-text">
                  {w}
                </text>
              ))}
              {grid.map((row, wd) =>
                row.map((c, hr) => (
                  <rect
                    key={`${wd}-${hr}`}
                    data-wd={wd}
                    data-hr={hr}
                    x={left + hr * pitch}
                    y={top + wd * pitch}
                    width={cell}
                    height={cell}
                    rx={2}
                    style={{ fill: `var(--heat-${level(valOf(c))})` }}
                  />
                )),
              )}
              {[0, 3, 6, 9, 12, 15, 18, 21].map((hr) => (
                <text key={hr} x={left + hr * pitch + cell / 2} y={top + 7 * pitch + 13} textAnchor="middle" className="axis-text num">
                  {pad(hr)}
                </text>
              ))}
            </svg>
          </div>
          <Tooltip tip={tip} width={width} />
          <details className="data-table">
            <summary>{tr("按小时汇总")}</summary>
            <table>
              <thead>
                <tr>
                  <th>{tr("小时")}</th>
                  <th>{metric === "tokens" ? "Tokens" : metric === "cost" ? tr("费用") : metric === "tools" ? tr("工具调用") : tr("消息")}</th>
                  <th>{tr("占比")}</th>
                </tr>
              </thead>
              <tbody>
                {hourTotals.map((v, hr) =>
                  v > 0 ? (
                    <tr key={hr}>
                      <td>
                        {pad(hr)}:00–{pad((hr + 1) % 24)}:00
                      </td>
                      <td>{fmt(v)}</td>
                      <td>{pct(v, totalVal)}%</td>
                    </tr>
                  ) : null,
                )}
              </tbody>
            </table>
          </details>
        </div>
      )}
    </section>
  );
}

function BehaviorCard({ data }: { data: Stats }) {
  const totalTools = data.toolCategories.reduce((n, c) => n + c.calls, 0);
  const maxCat = Math.max(1, ...data.toolCategories.map((c) => c.calls));

  const tok = data.total.tokens;
  const tokTotal = sum(tok);
  const subTok = sum(data.subagents.tokens);
  const compParts = [
    { key: "cacheRead", label: tr("缓存读取"), value: tok.cacheRead, color: "var(--series-1)" },
    { key: "cacheWrite", label: tr("缓存写入"), value: tok.cacheWrite, color: "var(--series-4)" },
    { key: "input", label: tr("新输入"), value: tok.input, color: "var(--series-2)" },
    { key: "output", label: tr("输出"), value: tok.output, color: "var(--series-3)" },
  ].filter((p) => p.value > 0);

  const depthSessions = data.depths.reduce((n, b) => n + b.sessions, 0);
  const depthTokens = data.depths.reduce((n, b) => n + b.tokens, 0);

  return (
    <section className="card behavior-card">
      <h3>{tr("协作与工具画像")}</h3>
      <p className="sub">{tr("Agent 动作拆解、Token 构成与会话深度分布")}</p>

      <div className="sub-section">
        <div className="sub-title">
          <span>{tr("工具动作分布")}</span>
          {totalTools > 0 && <span className="num">{tr("共 {0} 次", count(totalTools))}</span>}
        </div>
        {data.toolCategories.length === 0 ? (
          <div className="chart-empty small">{tr("这段时间没有工具调用")}</div>
        ) : (
          <>
            <div className="cat-list">
              {data.toolCategories.slice(0, 7).map((c) => (
                <div key={c.key} className="cat-row" title={c.tools.length ? tr("常见工具：{0}", c.tools.join(" · ")) : undefined}>
                  <span className="cat-label">{CATEGORY_LABELS[c.key] ?? c.key}</span>
                  <div className="cat-track">
                    <div
                      className="cat-bar"
                      style={{ width: `${(c.calls / maxCat) * 100}%`, background: CATEGORY_COLORS[c.key] ?? "var(--bar)" }}
                    />
                  </div>
                  <span className="cat-val num">
                    {count(c.calls)} <em>{pct(c.calls, totalTools)}%</em>
                  </span>
                </div>
              ))}
            </div>
            {data.topTools.length > 0 && (
              <details className="data-table">
                <summary>{tr("高频工具 (")}{data.topTools.length})</summary>
                <table>
                  <thead>
                    <tr>
                      <th>{tr("工具")}</th>
                      <th>{tr("分类")}</th>
                      <th>{tr("调用")}</th>
                    </tr>
                  </thead>
                  <tbody>
                    {data.topTools.map((t: ToolStat) => (
                      <tr key={t.key}>
                        <td title={t.key}>{t.key}</td>
                        <td>{CATEGORY_LABELS[t.category] ?? t.category}</td>
                        <td>{count(t.calls)}</td>
                      </tr>
                    ))}
                  </tbody>
                </table>
              </details>
            )}
          </>
        )}
      </div>

      {tokTotal > 0 && (
        <div className="sub-section">
          <div className="sub-title">
            <span>{tr("Token 构成")}</span>
            <span className="num">
              {[
                subTok > 0 ? tr("子会话占 {0}%", pct(subTok, tokTotal)) : "",
                data.fastCost > 0 ? tr("Fast 模式 {0}", usd(data.fastCost)) : "",
              ]
                .filter(Boolean)
                .join(" · ")}
            </span>
          </div>
          <div className="comp-bar" role="img" aria-label={tr("Token 构成比例")}>
            {compParts.map((p) => (
              <div
                key={p.key}
                style={{ width: `${(p.value / tokTotal) * 100}%`, background: p.color }}
                title={`${p.label} ${compact(p.value)} (${pct(p.value, tokTotal)}%)`}
              />
            ))}
          </div>
          <div className="comp-legend">
            {compParts.map((p) => (
              <span key={p.key}>
                <i style={{ background: p.color }} />
                {p.label} {pct(p.value, tokTotal)}% ({compact(p.value)})
              </span>
            ))}
          </div>
        </div>
      )}

      {depthSessions > 0 && (
        <div className="sub-section">
          <div className="sub-title">
            <span>{tr("会话深度分布")}</span>
            <span>{tr("会话占比 vs Token 占比")}</span>
          </div>
          <div className="depth-list">
            {data.depths.map((b: DepthBucket) => {
              const sPct = pct(b.sessions, depthSessions);
              const tPct = pct(b.tokens, depthTokens);
              return (
                <div key={b.label} className="depth-row">
                  <span className="depth-label">{displayLocale === "en-US" ? b.label.replace(/ 轮$/, " turns") : b.label}</span>
                  <div className="depth-bars">
                    <div className="depth-track" title={tr("会话 {0} 个 ({1}%)", count(b.sessions), sPct)}>
                      <div className="depth-bar sess" style={{ width: `${sPct}%` }} />
                    </div>
                    {depthTokens > 0 && (
                      <div className="depth-track" title={`Token ${compact(b.tokens)} (${tPct}%)${b.cost > 0 ? ` · ${usd(b.cost)}` : ""}`}>
                        <div className="depth-bar tok" style={{ width: `${tPct}%` }} />
                      </div>
                    )}
                  </div>
                  <span className="depth-val num">
                    {tr("{0}个 ({1}%)", count(b.sessions), sPct)}{depthTokens > 0 ? ` · ${tPct}% tok` : ""}
                  </span>
                </div>
              );
            })}
          </div>
        </div>
      )}
    </section>
  );
}

function TopSessionsCard({
  byCost,
  byTokens,
  byTurns,
  wsLabels,
  onOpen,
}: {
  byCost: TopSession[];
  byTokens: TopSession[];
  byTurns: TopSession[];
  wsLabels: Map<string, { name: string; hint: string }>;
  onOpen: (s: TopSession) => void;
}) {
  const [sortBy, setSortBy] = useState<"cost" | "tokens" | "turns">(() => (byCost.length > 0 ? "cost" : "tokens"));
  const effectiveSort = sortBy === "cost" && byCost.length === 0 ? "tokens" : sortBy;
  const list = effectiveSort === "cost" ? byCost : effectiveSort === "tokens" ? byTokens : byTurns;
  const max = Math.max(1e-9, ...list.map((s) => (effectiveSort === "cost" ? s.cost : effectiveSort === "tokens" ? s.tokens : s.turns)));

  return (
    <section className="card">
      <div className="card-head">
        <div>
          <h3>{tr("重度会话")}</h3>
          <p className="sub">{tr("当前筛选下最消耗资源或轮数最多的会话，点击直接阅读")}</p>
        </div>
        <div className="seg" role="radiogroup" aria-label={tr("重度会话排序")}>
          {byCost.length > 0 && (
            <button role="radio" aria-checked={effectiveSort === "cost"} className={effectiveSort === "cost" ? "on" : ""} onClick={() => setSortBy("cost")}>
              {tr("按费用")}
            </button>
          )}
          <button role="radio" aria-checked={effectiveSort === "tokens"} className={effectiveSort === "tokens" ? "on" : ""} onClick={() => setSortBy("tokens")}>
            {tr("按 Tokens")}
          </button>
          <button role="radio" aria-checked={effectiveSort === "turns"} className={effectiveSort === "turns" ? "on" : ""} onClick={() => setSortBy("turns")}>
            {tr("按轮数")}
          </button>
        </div>
      </div>
      {list.length === 0 ? (
        <div className="chart-empty">{tr("没有记录")}</div>
      ) : (
        <table className="rank">
          <thead>
            <tr>
              <th />
              <th>{tr("消息")}</th>
              <th>{tr("工具")}</th>
              <th>Tokens</th>
              <th>{tr("费用")}</th>
            </tr>
          </thead>
          <tbody>
            {list.map((s) => {
              const val = effectiveSort === "cost" ? s.cost : effectiveSort === "tokens" ? s.tokens : s.turns;
              const ws = s.workspace ? (wsLabels.get(s.workspace)?.name ?? projectName(s.workspace)) : "";
              return (
                <tr
                  key={s.id}
                  tabIndex={0}
                  onClick={() => onOpen(s)}
                  onKeyDown={(e) => e.key === "Enter" && onOpen(s)}
                  title={tr("{0}{1} · 点击打开阅读", s.title || tr("（无标题）"), s.workspace ? " · " + s.workspace : "")}
                >
                  <td className="rank-name">
                    <div>
                      <AgentIcon agent={s.agent} standalone />
                      <span>{s.title || tr("（无标题）")}</span>
                      {s.subagent && <small className="sub-badge">{s.subagent}</small>}
                      {ws && <small className="ws-hint">{ws}</small>}
                    </div>
                    <div className="rank-track">
                      <div className="rank-bar" style={{ width: `${(val / max) * 100}%`, background: agentColors[s.agent] ?? "var(--bar)" }} />
                    </div>
                  </td>
                  <td>{count(s.turns)}</td>
                  <td>{count(s.toolCalls)}</td>
                  <td>{compact(s.tokens)}</td>
                  <td>{s.cost > 0 ? usd(s.cost) : "—"}</td>
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </section>
  );
}

function Ranking({
  title,
  groups,
  metric = "turns",
  name,
  hint,
  color,
  icon,
  onPick,
  canPick,
}: {
  title: string;
  groups: Group[];
  metric?: "turns" | "tokens";
  name: (g: Group) => string;
  hint?: (g: Group) => string | undefined;
  color?: (g: Group) => string | undefined;
  icon?: (g: Group) => ReactNode;
  onPick: (g: Group) => void;
  canPick?: (g: Group) => boolean;
}) {
  const maxTokens = Math.max(0, ...groups.map((g) => sum(g.tokens)));
  const useTokens = metric === "tokens" && maxTokens > 0;
  const max = useTokens ? maxTokens : Math.max(1, ...groups.map((g) => g.turns));
  const hasAnyCost = groups.some((g) => g.cost > 0);
  return (
    <section className="card">
      <h3>{title}</h3>
      {groups.length === 0 ? (
        <div className="chart-empty">{tr("没有记录")}</div>
      ) : (
        <table className="rank">
          <thead>
            <tr>
              <th />
              <th>{tr("消息")}</th>
              <th>{tr("会话")}</th>
              <th>Tokens</th>
              {hasAnyCost && <th>{tr("费用")}</th>}
            </tr>
          </thead>
          <tbody>
            {groups.map((g) => {
              const clickable = canPick ? canPick(g) : true;
              const val = useTokens ? sum(g.tokens) : g.turns;
              const sub = hint?.(g);
              const tipBase = name(g);
              return (
                <tr
                  key={g.key}
                  className={clickable ? "" : "no-pick"}
                  tabIndex={clickable ? 0 : -1}
                  onClick={() => clickable && onPick(g)}
                  onKeyDown={(e) => clickable && e.key === "Enter" && onPick(g)}
                  title={clickable ? tr("{0} · 点击查看这些会话", tipBase) : tipBase}
                >
                  <td className="rank-name">
                    <div>
                      {icon ? icon(g) : color && <i className="dot" style={{ background: color(g) }} />}
                      <span>{name(g)}</span>
                      {sub && <small className="ws-hint">{sub}</small>}
                    </div>
                    <div className="rank-track">
                      <div className="rank-bar" style={{ width: `${(val / max) * 100}%`, background: color?.(g) ?? "var(--bar)" }} />
                    </div>
                  </td>
                  <td>{count(g.turns)}</td>
                  <td>{count(g.sessions)}</td>
                  <td>{compact(sum(g.tokens))}</td>
                  {hasAnyCost && <td>{g.cost > 0 ? usd(g.cost) : "—"}</td>}
                </tr>
              );
            })}
          </tbody>
        </table>
      )}
    </section>
  );
}
