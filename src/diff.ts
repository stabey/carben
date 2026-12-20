import { tr } from "./i18n";

/** A diff line is kept, added, removed or a gap between changed sections. */
export interface DiffLine {
  op: " " | "+" | "-" | "…";
  text: string;
}

const CONTEXT = 3;
const MAX_CELLS = 250_000;

/** The lines that turn a into b, with long unchanged stretches cut down. */
export function diffLines(a: string[], b: string[]): DiffLine[] {
  let start = 0;
  while (start < a.length && start < b.length && a[start] === b[start]) start++;
  let ea = a.length;
  let eb = b.length;
  while (ea > start && eb > start && a[ea - 1] === b[eb - 1]) {
    ea--;
    eb--;
  }
  const out: DiffLine[] = a.slice(0, start).map((text) => ({ op: " ", text }));
  const x = a.slice(start, ea);
  const y = b.slice(start, eb);
  if (x.length * y.length > MAX_CELLS) {
    for (const text of x) out.push({ op: "-", text });
    for (const text of y) out.push({ op: "+", text });
  } else {
    // lcs[i*(m+1)+j] is the longest common run of x[i:] and y[j:].
    const n = x.length;
    const m = y.length;
    const lcs = new Uint32Array((n + 1) * (m + 1));
    for (let i = n - 1; i >= 0; i--) {
      for (let j = m - 1; j >= 0; j--) {
        lcs[i * (m + 1) + j] = x[i] === y[j] ? lcs[(i + 1) * (m + 1) + j + 1]! + 1 : Math.max(lcs[(i + 1) * (m + 1) + j]!, lcs[i * (m + 1) + j + 1]!);
      }
    }
    let i = 0;
    let j = 0;
    while (i < n || j < m) {
      if (i < n && j < m && x[i] === y[j]) {
        out.push({ op: " ", text: x[i]! });
        i++;
        j++;
      } else if (i < n && (j === m || lcs[(i + 1) * (m + 1) + j]! >= lcs[i * (m + 1) + j + 1]!)) {
        // Removals before additions, as diffs are read.
        out.push({ op: "-", text: x[i]! });
        i++;
      } else {
        out.push({ op: "+", text: y[j]! });
        j++;
      }
    }
  }
  for (const text of a.slice(ea)) out.push({ op: " ", text });
  return trimContext(out);
}

/** Cuts runs of kept lines down to CONTEXT lines on each side of a change. */
function trimContext(lines: DiffLine[]): DiffLine[] {
  const out: DiffLine[] = [];
  let i = 0;
  while (i < lines.length) {
    if (lines[i]!.op !== " ") {
      out.push(lines[i++]!);
      continue;
    }
    let j = i;
    while (j < lines.length && lines[j]!.op === " ") j++;
    const head = i === 0 ? 0 : CONTEXT;
    const tail = j === lines.length ? 0 : CONTEXT;
    if (j - i > head + tail + 1) {
      out.push(...lines.slice(i, i + head));
      out.push({ op: "…", text: tr("{0} 行未变", j - i - head - tail) });
      out.push(...lines.slice(j - tail, j));
    } else {
      out.push(...lines.slice(i, j));
    }
    i = j;
  }
  return out;
}

/** How many lines a diff or patch adds and removes. */
export function diffStat(lines: { op: string }[]): { added: number; removed: number } {
  let added = 0;
  let removed = 0;
  for (const l of lines) {
    if (l.op === "+") added++;
    else if (l.op === "-") removed++;
  }
  return { added, removed };
}

/** The lines of a patch (unified diff, apply_patch, or omp's edit format), by what each does. */
export function patchLines(patch: string): DiffLine[] {
  return patch.split("\n").map((text) => {
    if (text.startsWith("+++") || text.startsWith("---") || text.startsWith("***")) return { op: "…", text };
    if (text.startsWith("+")) return { op: "+", text: text.slice(1) };
    if (text.startsWith("-")) return { op: "-", text: text.slice(1) };
    if (text.startsWith("@@") || /^\[.+#[0-9A-F]+\]$/.test(text) || /^[A-Z]+ \d/.test(text)) return { op: "…", text };
    return { op: " ", text: text.startsWith(" ") ? text.slice(1) : text };
  });
}
