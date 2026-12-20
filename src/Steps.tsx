import { tr } from "./i18n";
import { memo, useMemo, useState } from "react";
import type { DiffLine } from "./diff";
import { Icon } from "./Icons";
import { Markdown } from "./Markdown";
import type { Message } from "./mygo";
import { describe, readResult, verbs, type Call, type Category, type PlanItem } from "./tools";

/** A tool call and its result, as one line that opens to show both. */
export const Step = memo(function Step({ call, result, workspace, focused }: { focused: boolean; call: Message | null; result: Message | null; workspace: string }) {
  const [expanded, setExpanded] = useState(false);
  const c = useMemo(() => (call ? describe(call.toolName, call.text, workspace) : null), [call, workspace]);
  const r = useMemo(() => (result ? readResult(result.text, result.kind === "error") : null), [result]);
  const cat: Category = c?.category ?? "other";
  return (
    <details onToggle={(e) => setExpanded(e.currentTarget.open)} className={`step${r?.failed ? " failed" : ""}`} data-seq={call?.seq ?? result?.seq}>
      <summary title={c ? `${c.tool}${c.label ? ` · ${c.label}` : ""}` : undefined}>
        <Icon name={cat} />
        <span className="verb">{c ? (cat === "other" ? c.tool : verbs[cat]) : tr("结果")}</span>
        <span className="target">{c?.target}</span>
        <span className="step-meta">
          {!!c?.added && <span className="add">+{c.added}</span>}
          {!!c?.removed && <span className="del">−{c.removed}</span>}
          {r?.failed ? <span className="bad">{r.note || tr("出错")}</span> : r?.note && <span>{r.note}</span>}
          {call && !result && <span title={tr("记录里没有这次调用的结果")}>{tr("无结果")}</span>}
        </span>
      </summary>
      {(focused || expanded) && (
        <div className="step-body">
          {c && <CallBody c={c} />}
          {result && r && (
            <div className="output" data-seq={result.seq}>
              {c && <div className="output-head">{r.failed ? tr("出错") : tr("输出")}</div>}
              <pre className={r.failed ? "bad" : ""}>{r.text || tr("（没有输出）")}</pre>
              {result.truncated && <div className="cut">{tr("（过长，已截断）")}</div>}
            </div>
          )}
          {call?.truncated && <div className="cut">{tr("（调用参数过长，已截断）")}</div>}
        </div>
      )}
    </details>
  );
});

function CallBody({ c }: { c: Call }) {
  const head = (
    <div className="call-head">
      <span className="tool">{c.tool}</span>
      {c.label && <span className="label">{c.label}</span>}
    </div>
  );
  switch (c.category) {
    case "shell":
      return (
        <>
          {head}
          {c.command ? <Code text={c.command} prompt="$ " /> : <Fields c={c} />}
        </>
      );
    case "script":
      return (
        <>
          {head}
          {c.code ? <Code text={c.code} /> : <Fields c={c} />}
        </>
      );
    case "edit":
      return (
        <>
          {head}
          {c.diff ? <Diff lines={c.diff} /> : <Fields c={c} />}
        </>
      );
    case "write":
      return (
        <>
          {head}
          {c.content ? <Code text={c.content} /> : <Fields c={c} />}
        </>
      );
    case "plan":
      return (
        <>
          {head}
          {c.plan && <Plan items={c.plan} />}
          {c.body && <Markdown text={c.body} />}
          {!c.plan && !c.body && <Fields c={c} />}
        </>
      );
    case "agent":
    case "message":
      return (
        <>
          {head}
          {c.body ? <Markdown text={c.body} /> : <Fields c={c} />}
        </>
      );
    default:
      return (
        <>
          {head}
          <Fields c={c} />
        </>
      );
  }
}

/** Code with a copy button; the prompt, if any, is not copied. */
function Code({ text, prompt }: { text: string; prompt?: string }) {
  return (
    <div className="codeblock">
      <button className="copy-code" title={tr("复制")}>
        <Icon name="copy" />
      </button>
      <pre>
        {prompt && <span className="prompt">{prompt}</span>}
        <code>{text}</code>
      </pre>
    </div>
  );
}

function Diff({ lines }: { lines: DiffLine[] }) {
  return (
    <pre className="diff">
      {lines.map((l, i) => (
        <div key={i} className={l.op === "+" ? "add" : l.op === "-" ? "del" : l.op === "…" ? "gap" : ""}>
          <span className="sign">{l.op === "…" ? "" : l.op}</span>
          {l.text || " "}
        </div>
      ))}
    </pre>
  );
}

function Plan({ items }: { items: PlanItem[] }) {
  return (
    <ul className="plan">
      {items.map((p, i) => (
        <li key={i} className={p.status}>
          <span className="box">{p.status === "done" ? "✓" : p.status === "active" ? "◐" : ""}</span>
          {p.text}
        </li>
      ))}
    </ul>
  );
}

/** An input shown field by field: short values on one line, long text below. */
function Fields({ c }: { c: Call }) {
  if (!c.input) return c.raw ? <pre className="raw">{c.raw}</pre> : null;
  const entries = Object.entries(c.input).filter(([, v]) => v !== null && v !== "" && v !== false);
  if (entries.length === 0) return null;
  return (
    <dl className="fields">
      {entries.map(([k, v]) => {
        const text = typeof v === "string" ? v : JSON.stringify(v, null, 2);
        const long = text.length > 80 || text.includes("\n");
        return (
          <div key={k} className={long ? "long" : ""}>
            <dt>{k}</dt>
            <dd>{long ? <pre>{text}</pre> : text}</dd>
          </div>
        );
      })}
    </dl>
  );
}

/** "12 个步骤 · 命令 6 · 读取 4": what a run of steps did, for its collapsed line. */
export function summarize(calls: (Message | null)[], thoughts: number): string {
  const counts = new Map<Category, number>();
  for (const m of calls) {
    const cat = m ? describe(m.toolName, "", "").category : "other";
    counts.set(cat, (counts.get(cat) ?? 0) + 1);
  }
  const top = [...counts].sort((a, b) => b[1] - a[1]).slice(0, 3);
  const parts: string[] = [];
  if (calls.length) parts.push(tr("{0} 个步骤", calls.length));
  for (const [cat, n] of top) if (counts.size > 1 || cat !== "other") parts.push(`${verbs[cat]} ${n}`);
  if (thoughts) parts.push(tr("思考"));
  return parts.join(" · ");
}
