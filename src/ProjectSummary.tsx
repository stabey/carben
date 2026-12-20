import { useEffect, useState } from "react";
import { Icon } from "./Icons";
import { agentName, agentColors, projectName, tokens, usd } from "./format";
import { displayLocale, tr } from "./i18n";
import { Library, type Filter, type ProjectSummary as Summary, type Tokens } from "./mygo";

const sum = (t: Tokens) => t.input + t.cacheRead + t.cacheWrite + t.output;
const count = (n: number) => n.toLocaleString(displayLocale);

export function ProjectSummary({ filter, version, onOpen }: { filter: Filter; version: number; onOpen: () => void }) {
  const [result, setResult] = useState<{ filter: Filter; data?: Summary }>();
  useEffect(() => {
    let live = true;
    const { agents, models, hosts, since, until, workspace, exactWorkspace } = filter;
    Library.projectSummary({ agents, models, hosts, since, until, workspace, exactWorkspace })
      .then((data) => live && setResult({ filter, data }))
      .catch(() => live && setResult({ filter }));
    return () => { live = false; };
  }, [filter, version]);

  const current = result?.filter === filter ? result : undefined;
  const total = current?.data?.total;
  const usage = total ? sum(total.tokens) : 0;
  const shares = (current?.data?.agents ?? [])
    .map((g) => ({ agent: g.key, value: sum(g.tokens) }))
    .filter((g) => g.value > 0)
    .sort((a, b) => b.value - a.value);
  const name = projectName(filter.workspace) || tr("未记录目录");
  const breakdown = shares.map(({ agent, value }) => `${agentName(agent)} · ${count(value)} tokens`).join("\n");
  return (
    <button className="project-summary" onClick={onOpen} title={tr("查看项目统计")}>
      <span className="project-summary-head">
        <Icon name="folder" />
        <strong>{name}</strong>
        <span>{tr("统计 ›")}</span>
      </span>
      {filter.workspace && <span className="project-path" title={filter.workspace}>{filter.workspace}</span>}
      {total ? (
        <span className="project-metrics num">
          <span><b>{count(total.sessions)}</b>{tr("会话")}</span>
          <span><b>{count(total.turns)}</b>{tr("提问")}</span>
          <span title={count(usage) + " tokens"}><b>{tokens(usage)}</b>Tokens</span>
          <span title={tr("按官方 API 标准单价估算（USD）")}><b>{total.cost > 0 ? usd(total.cost) : "—"}</b>{tr("估算费用")}</span>
        </span>
      ) : <span className="project-path">{current ? tr("载入失败") : tr("正在载入…")}</span>}
      {shares.length > 0 && (
        <span className="project-distribution" title={breakdown}>
          <span className="project-bar">
            {shares.map(({ agent, value }) => (
              <span key={agent} style={{ flex: value, background: agentColors[agent] ?? "var(--muted)" }} />
            ))}
          </span>
          <span className="project-legend">
            {shares.slice(0, 2).map(({ agent, value }) => (
              <span key={agent}>
                <i style={{ background: agentColors[agent] ?? "var(--muted)" }} />
                {agentName(agent)} {Math.round(value * 100 / usage)}%
              </span>
            ))}
            {shares.length > 2 && <span>+{shares.length - 2}</span>}
          </span>
        </span>
      )}
    </button>
  );
}
