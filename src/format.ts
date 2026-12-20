// Formatting shared by the list and the reader.
import { tr, displayLocale } from "./i18n";
const pad = (n: number) => String(n).padStart(2, "0");

/** A time as lists show it: 14:20 today, 昨天 14:20, 12-01, or 2025-11-03. */
export function when(ms: number, now = Date.now()): string {
  if (!ms) return "";
  const d = new Date(ms);
  const today = new Date(now);
  const hm = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const startOfToday = new Date(today.getFullYear(), today.getMonth(), today.getDate()).getTime();
  if (ms >= startOfToday) return hm;
  if (ms >= startOfToday - 86_400_000) return tr("昨天 {0}", hm);
  if (d.getFullYear() === today.getFullYear()) return `${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

/** A full date and time, for tooltips and headers. */
export function fullTime(ms: number): string {
  if (!ms) return "";
  const d = new Date(ms);
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())} ${pad(d.getHours())}:${pad(d.getMinutes())}`;
}

/** The last two parts of a path, which tell projects apart. */
export function shortPath(p: string): string {
  if (!p) return "";
  const parts = p.split(/[\\/]+/).filter(Boolean);
  if (parts.length <= 2) return p;
  return "…/" + parts.slice(-2).join("/");
}

/** Just the folder name of a path (or the root "/" / "C:\\"). */
export function projectName(p: string): string {
  const s = p.trim();
  if (!s) return "";
  if (s === "/") return "/";
  if (/^[A-Za-z]:[\\/]*$/.test(s)) return s.slice(0, 2).toUpperCase() + "\\";
  const parts = s.split(/[\\/]+/).filter(Boolean);
  return parts.at(-1) ?? s;
}

export interface WorkspaceLabel {
  name: string;
  hint: string;
}

/**
 * Labels a list of workspace paths by folder name, adding the shortest parent
 * suffix only when two or more paths share the same folder name.
 */
export function workspaceLabels(paths: string[]): Map<string, WorkspaceLabel> {
  interface Entry {
    raw: string;
    name: string;
    parents: string[];
  }
  const byName = new Map<string, Entry[]>();
  const out = new Map<string, WorkspaceLabel>();
  for (const raw of paths) {
    if (out.has(raw)) continue;
    const name = projectName(raw);
    const s = raw.trim();
    const isRoot = !s || s === "/" || /^[A-Za-z]:[\\/]*$/.test(s);
    const parts = isRoot ? [] : s.split(/[\\/]+/).filter(Boolean);
    const entry: Entry = { raw, name, parents: parts.slice(0, -1) };
    const key = name.toLowerCase();
    const list = byName.get(key);
    if (list) list.push(entry);
    else byName.set(key, [entry]);
    out.set(raw, { name, hint: "" });
  }
  for (const group of byName.values()) {
    if (group.length < 2) continue;
    for (const e of group) {
      let hint = "";
      if (e.parents.length === 0) {
        hint = "/";
      } else {
        for (let depth = 1; depth <= Math.min(3, e.parents.length); depth++) {
          const cand = e.parents.slice(-depth).join("/");
          const clash = group.some((o) => o !== e && o.parents.slice(-depth).join("/").toLowerCase() === cand.toLowerCase());
          hint = cand;
          if (!clash) break;
        }
      }
      out.set(e.raw, { name: e.name, hint });
    }
  }
  return out;
}

/** A token count: 980, 12.3k, 4.1M, 66M, 1.5B; a whole number drops its ".0". */
export function tokens(n: number): string {
  const short = (v: number, unit: string) => (v < 10 ? v.toFixed(1).replace(/\.0$/, "") : Math.round(v).toString()) + unit;
  if (n < 1000) return String(n);
  if (n < 1e6) return short(n / 1e3, "k");
  if (n < 1e9) return short(n / 1e6, "M");
  return short(n / 1e9, "B");
}

/** An estimated USD cost: $0, <$0.01 (or $0.0042 when precise), $1.85, $142.5, $1,240. */
export function usd(n: number, precise = false): string {
  if (!Number.isFinite(n) || n <= 0) return "$0";
  if (n < 0.01) {
    if (!precise) return "<$0.01";
    const s = n.toFixed(4).replace(/0+$/, "").replace(/\.$/, "");
    return s === "0" ? "<$0.0001" : `$${s}`;
  }
  if (n < 100) return `$${n.toFixed(2)}`;
  if (n < 1000) return `$${n.toFixed(1).replace(/\.0$/, "")}`;
  return `$${Math.round(n).toLocaleString(displayLocale)}`;
}

/** A size in bytes: 980 B, 12.3 KB, 4.1 MB, 1.2 GB. */
export function bytes(n: number): string {
  if (n < 1024) return `${n} B`;
  const units = ["KB", "MB", "GB", "TB"];
  let v = n / 1024;
  let i = 0;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v < 10 ? 1 : 0)} ${units[i]}`;
}

const cjkChar = /[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}\p{Script=Hangul}]/u;

/** The words of a query, for highlighting what it found (mirrors textindex.Needles). */
export function needles(query: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  const add = (s: string) => {
    const low = s.toLowerCase();
    if (!low || seen.has(low)) return;
    seen.add(low);
    out.push(s);
  };
  for (const raw of query.split(/\s+/)) {
    const word = raw.replace(/^["'*]+|["'*]+$/g, "");
    if (!word) continue;
    let cur = "";
    let curCjk = false;
    const flush = () => {
      if (!cur) return;
      add(cur);
      if (curCjk) {
        const chars = [...cur];
        if (chars.length >= 4) {
          for (let i = 0; i + 1 < chars.length; i++) add(chars[i]! + chars[i + 1]!);
        }
      }
      cur = "";
    };
    for (const ch of word) {
      const isCjk = cjkChar.test(ch);
      if (cur && isCjk !== curCjk) flush();
      curCjk = isCjk;
      cur += ch;
    }
    flush();
  }
  return out.sort((a, b) => [...b].length - [...a].length);
}

/** Sources with editor IDs that cannot reliably be resumed from a terminal. */
export function copyIDOnly(agent: string): boolean {
  return agent === "workbuddy" || agent === "cursor";
}

const agentNames: Record<string, string> = {
  agy: "Antigravity", claude: "Claude Code", codex: "Codex", omp: "omp",
  codebuddy: "CodeBuddy", workbuddy: "WorkBuddy", pi: "Pi",
  opencode: "OpenCode", cursor: "Cursor", qwen: "Qwen Code",
};

export function agentName(id: string): string {
  return Object.hasOwn(agentNames, id) ? agentNames[id]! : id;
}

/** Display and chart stacking order. Colors are defined in style.css. */
export const agentOrder = ["agy", "claude", "codex", "omp", "codebuddy", "workbuddy", "pi", "opencode", "cursor", "qwen"];

export const agentColors: Record<string, string> = Object.fromEntries(agentOrder.map((a) => [a, `var(--agent-${a})`]));

/** Accessible categorical series colors (in style.css), used for model breakdown. */
export const modelPalette = [1, 2, 3, 4, 5, 6].map((i) => `var(--series-${i})`);

/** Sorts agent names into agentOrder, unknown ones last. */
export function byAgentOrder(a: string, b: string): number {
  const i = agentOrder.indexOf(a), j = agentOrder.indexOf(b);
  return (i < 0 ? 99 : i) - (j < 0 ? 99 : j) || a.localeCompare(b);
}

/** Match a stats preset when possible, otherwise keep the original bounds. */
export function projectRange(since: number, until: number, now = new Date()) {
  if (!until) {
    if (!since) return "all";
    if (since === (Math.floor(now.getTime() / 3600_000) - 23) * 3600_000) return "1";
    for (const days of [7, 30]) {
      const start = new Date(now.getFullYear(), now.getMonth(), now.getDate() - days + 1);
      if (since === start.getTime()) return days === 7 ? "7" : "30";
    }
  }
  return { since, until };
}

/** A time filter as the sidebar shows it: 12月18日, 12月18日 14:00–15:00, 12月1日 起, or a range. */
export function windowLabel(since: number, until: number): string {
  const pad2 = (n: number) => String(n).padStart(2, "0");
  const d = (ms: number) => {
    const x = new Date(ms);
    return tr("{0}月{1}日", x.getMonth() + 1, x.getDate());
  };
  const hm = (ms: number) => {
    const x = new Date(ms);
    return `${pad2(x.getHours())}:${pad2(x.getMinutes())}`;
  };
  const isMid = (ms: number) => {
    const x = new Date(ms);
    return x.getHours() === 0 && x.getMinutes() === 0;
  };
  if (since && until) {
    if (until - since <= 3600_000 + 1000 && (!isMid(since) || !isMid(until))) {
      return `${d(since)} ${hm(since)}–${hm(until)}`;
    }
    if (isMid(since) && isMid(until)) {
      return until - since <= 25 * 3600_000 ? d(since) : `${d(since)} – ${d(until - 1)}`;
    }
    return `${d(since)} ${hm(since)} – ${d(until)} ${hm(until)}`;
  }
  if (since) return isMid(since) ? tr("{0} 起", d(since)) : tr("{0} {1} 起", d(since), hm(since));
  return tr("{0} 前", d(until - 1));
}
