// Classify tool calls and extract the fields shown in the reader.
import { tr } from "./i18n";
import { diffLines, diffStat, patchLines, type DiffLine } from "./diff";

export type Category = "shell" | "script" | "read" | "edit" | "write" | "search" | "web" | "plan" | "agent" | "message" | "wait" | "other";

export const verbs: Record<Category, string> = {
  shell: tr("运行命令"),
  script: tr("运行脚本"),
  read: tr("读取"),
  edit: tr("编辑"),
  write: tr("写入"),
  search: tr("搜索"),
  web: tr("网页"),
  plan: tr("计划"),
  agent: tr("子任务"),
  message: tr("消息"),
  wait: tr("等待"),
  other: tr("工具"),
};

const byName: Record<string, Category> = {};
const table: [Category, string][] = [
  ["shell", "bash exec_command run_command run_shell_command shell local_shell write_stdin run_terminal_cmd terminal"],
  ["script", "exec js eval python js_reset notebookedit"],
  ["read", "read read_file view view_file open_file cat"],
  ["edit", "edit edit_file multiedit apply_patch str_replace str_replace_editor replace replace_file_content multi_replace_file_content"],
  ["write", "write write_file create_file write_to_file"],
  ["search", "grep glob search find rg ls list_dir list_directory codebase_search grep_search find_by_name toolsearch"],
  ["web", "websearch web_search search_web webfetch web_fetch fetch read_url_content browse"],
  ["plan", "todowrite todo todo_write update_plan update_steps exit_plan_mode enter_plan_mode exitplanmode"],
  ["agent", "task agent spawn_agent swarm followup_task send_message wait_agent list_agents interrupt_agent manage_task taskstop taskcreate"],
  ["message", "post_message send_message_to_user_async request_user_input_async request_user_input sendmessage senduserfile pushnotification notify_user askuserquestion wrap_up"],
  ["wait", "wait sleep swarm_wait read_board monitor"],
];
for (const [cat, names] of table) for (const n of names.split(" ")) byName[n] = cat;

export interface PlanItem {
  text: string;
  status: "done" | "active" | "todo";
}

/** What a tool call did, for showing. */
export interface Call {
  category: Category;
  /** The tool's own name, with an MCP server's prefix made readable. */
  tool: string;
  /** One line: the command, path, pattern or query. */
  target: string;
  /** The agent's own words for the step, when it gave them. */
  label: string;
  /** The input as sent, parsed when it is JSON. */
  input: Record<string, unknown> | null;
  raw: string;
  command?: string;
  code?: string;
  diff?: DiffLine[];
  content?: string;
  plan?: PlanItem[];
  /** Text to read as Markdown: a message, a brief, a plan. */
  body?: string;
  added?: number;
  removed?: number;
}

type Obj = Record<string, unknown>;

function parse(raw: string): Obj | null {
  if (!raw.startsWith("{")) return null;
  try {
    const v: unknown = JSON.parse(raw);
    return v && typeof v === "object" && !Array.isArray(v) ? (v as Obj) : null;
  } catch {
    return null;
  }
}

/** The first of keys whose value is a non-empty string, or a list of strings. */
function field(o: Obj | null, ...keys: string[]): string {
  for (const k of keys) {
    const v = o?.[k];
    if (typeof v === "string" && v.trim()) return v;
    if (Array.isArray(v) && v.length && v.every((x) => typeof x === "string")) return v.join(" ");
  }
  return "";
}

function num(o: Obj | null, ...keys: string[]): number | null {
  for (const k of keys) {
    const v = o?.[k];
    if (typeof v === "number") return v;
  }
  return null;
}

const firstLine = (s: string) => s.trim().split("\n", 1)[0] ?? "";

/** A path made relative to the session's working directory, or to home. */
export function relPath(p: string, workspace: string): string {
  if (workspace && p.startsWith(workspace + "/")) return p.slice(workspace.length + 1);
  if (workspace && p.startsWith(workspace + "\\")) return p.slice(workspace.length + 1);
  return p.replace(/^\/(Users|home)\/[^/]+\//, "~/").replace(/^[A-Za-z]:\\Users\\[^\\]+\\/, "~\\");
}

/** mcp__server__tool, and omp's mcp_server__tool_hash, as server · tool. */
function toolName(name: string): { short: string; shown: string } {
  const m = /^mcp_{1,2}([^_].*?)__(.+?)(_[0-9a-f]{12})?$/.exec(name);
  if (!m) return { short: name.toLowerCase(), shown: name };
  const tool = m[2]!.replace(new RegExp(`^${m[1]}_`), "");
  return { short: tool.toLowerCase(), shown: `${m[1]} · ${tool}` };
}

function planItems(o: Obj | null): PlanItem[] | undefined {
  for (const k of ["todos", "items", "steps", "plan", "tasks", "list"]) {
    const v = o?.[k];
    if (!Array.isArray(v) || v.length === 0) continue;
    const items: PlanItem[] = [];
    for (const it of v) {
      if (typeof it === "string") {
        items.push({ text: it, status: "todo" });
        continue;
      }
      if (!it || typeof it !== "object") continue;
      const e = it as Obj;
      const text = field(e, "content", "title", "text", "task", "step", "description", "name");
      if (!text) continue;
      const st = String(e.status ?? e.state ?? (e.done === true ? "done" : "")).toLowerCase();
      const status = /^(completed?|done|finished|success)$/.test(st) ? "done" : /^(in[_-]?progress|active|running|doing|started)$/.test(st) ? "active" : "todo";
      items.push({ text, status });
    }
    if (items.length) return items;
  }
  return undefined;
}

/** The old and new text of each replacement an edit makes. */
function replacements(o: Obj | null): [string, string][] {
  const pairs: [string, string][] = [];
  const one = (e: Obj | null) => {
    const keys: [string, string][] = [
      ["old_string", "new_string"],
      ["oldString", "newString"],
      ["Target", "Replacement"],
      ["TargetContent", "ReplacementContent"],
      ["old_str", "new_str"],
      ["oldText", "newText"],
      ["search", "replace"],
    ];
    for (const [a, b] of keys) {
      const x = e?.[a];
      const y = e?.[b];
      if (typeof x === "string" && typeof y === "string") {
        pairs.push([x, y]);
        return;
      }
    }
  };
  one(o);
  for (const k of ["edits", "Edits", "ReplacementChunks", "replacements"]) {
    const v = o?.[k];
    if (Array.isArray(v)) for (const e of v) one(e && typeof e === "object" ? (e as Obj) : null);
  }
  return pairs;
}

const patchPath = (p: string) => /^\*\*\* (?:Update|Add|Delete) File: (.+)$/m.exec(p)?.[1] ?? /^\[(.+?)#[0-9A-F]+\]$/m.exec(p)?.[1] ?? "";

/**
 * The tool call a Codex script consists of, unwrapped from text(…), await
 * and .output, or "" when the script does more than call one tool.
 */
function oneCall(code: string): string {
  let s = code.trim().replace(/;$/, "");
  s = s.replace(/^text\(([\s\S]*)\)$/, "$1").replace(/,\s*\{[^{}]*\}\s*$/, "").replace(/^\(([\s\S]*)\)\.output$/, "$1").replace(/^await\s+/, "");
  return /^tools\.\w+\([\s\S]*\)$/.test(s) && s.split("tools.").length === 2 ? s : "";
}

/** The patch given to apply_patch in a Codex script, if it is a plain template string. */
function jsPatch(code: string): string {
  const m = /tools\.apply_patch\(\s*`((?:[^`\\$]|\\.|\$(?!\{))*)`/.exec(code);
  return m ? m[1]!.replace(/\\([`\\$])/g, "$1") : "";
}

/** The command of the first exec_command call in a Codex script, if it is a plain string. */
export function jsCommand(code: string): string {
  const m = /tools\.exec_command\(\{\s*cmd\s*:\s*(?:"((?:[^"\\]|\\.)*)"|'((?:[^'\\]|\\.)*)'|`((?:[^`\\$]|\\.|\$(?!\{))*)`)/.exec(code);
  if (!m) return "";
  if (m[3] !== undefined) return m[3].replace(/\\([`\\$])/g, "$1");
  const body = m[1] ?? m[2]!.replace(/\\'/g, "'").replace(/"/g, '\\"');
  try {
    return JSON.parse(`"${body}"`) as string;
  } catch {
    return body;
  }
}

/** Sorts a tool call and picks out what it did. */
export function describe(name: string, raw: string, workspace: string): Call {
  const { short, shown } = toolName(name);
  const category: Category = byName[short] ?? "other";
  const input = parse(raw);
  const c: Call = { category, tool: shown, target: "", label: field(input, "description", "toolSummary"), input, raw };
  const path = relPath(field(input, "file_path", "path", "Path", "filePath", "target_file", "AbsolutePath", "TargetFile", "notebook_path"), workspace);

  switch (category) {
    case "shell": {
      c.command = field(input, "command", "cmd", "CommandLine", "script", "chars") || (input ? "" : raw);
      c.target = firstLine(c.command);
      break;
    }
    case "script": {
      c.code = field(input, "code", "script", "source", "input") || (input ? "" : raw);
      const call = oneCall(c.code);
      const cmd = call.startsWith("tools.exec_command(") ? jsCommand(call) : "";
      const patch = call.startsWith("tools.apply_patch(") ? jsPatch(call) : "";
      if (cmd) {
        // Codex in code mode wraps each command in a script: show the command.
        c.category = "shell";
        c.command = cmd;
        c.target = firstLine(cmd);
      } else if (patch) {
        c.category = "edit";
        c.diff = patchLines(patch);
        Object.assign(c, diffStat(c.diff));
        c.target = relPath(patchPath(patch), workspace);
      } else {
        c.target = field(input, "title") || firstLine(jsCommand(c.code) || c.code);
      }
      break;
    }
    case "read": {
      const from = num(input, "offset", "StartLine", "start_line");
      const to = num(input, "EndLine", "end_line");
      const limit = num(input, "limit");
      let range = "";
      if (from != null && to != null) range = `:${from}-${to}`;
      else if (from != null && limit != null) range = `:${from}-${from + limit}`;
      else if (from != null) range = `:${from}`;
      c.target = path + range;
      break;
    }
    case "edit": {
      const pairs = replacements(input);
      const patch = pairs.length ? "" : field(input, "input", "patch", "diff") || (input ? "" : raw);
      if (pairs.length) {
        c.diff = [];
        for (const [a, b] of pairs) {
          if (c.diff.length) c.diff.push({ op: "…", text: "" });
          c.diff.push(...diffLines(a.split("\n"), b.split("\n")));
        }
      } else if (patch) {
        c.diff = patchLines(patch);
      }
      if (c.diff) Object.assign(c, diffStat(c.diff));
      c.target = path || relPath(patchPath(patch), workspace);
      break;
    }
    case "write": {
      c.content = field(input, "content", "Content", "contents", "CodeContent", "file_text");
      c.added = c.content ? c.content.replace(/\n$/, "").split("\n").length : 0;
      c.target = path;
      break;
    }
    case "search": {
      const pattern = field(input, "pattern", "query", "Pattern", "Query", "glob", "regex", "SearchPath");
      const where = relPath(field(input, "path", "Path", "SearchDirectory", "DirectoryPath"), workspace);
      c.target = [pattern, where && where !== pattern ? `· ${where}` : ""].filter(Boolean).join(" ");
      break;
    }
    case "web": {
      c.target = field(input, "query", "url", "Url", "q", "Query");
      break;
    }
    case "plan": {
      c.plan = planItems(input);
      c.body = field(input, "plan");
      if (c.plan) {
        const done = c.plan.filter((p) => p.status === "done").length;
        const active = c.plan.find((p) => p.status === "active");
        c.target = tr("{0}/{1} 完成{2}", done, c.plan.length, active ? ` · ${active.text}` : "");
      } else {
        c.target = field(input, "op", "explanation", "intro") || firstLine(c.body ?? "");
      }
      break;
    }
    case "agent": {
      c.body = field(input, "message", "prompt", "brief", "task", "text", "goal");
      c.target = field(input, "task_name", "name", "title", "description", "target", "subagent_type", "action", "Action") || firstLine(c.body);
      break;
    }
    case "message": {
      c.body = field(input, "text", "message", "caption", "recap", "question", "body", "prompt");
      c.target = firstLine(c.body) || field(input, "files");
      break;
    }
    case "wait": {
      const ms = num(input, "duration_ms", "yield_time_ms", "timeout_ms");
      c.target = ms != null ? `${(ms / 1000).toFixed(ms < 10_000 ? 1 : 0)}s` : field(input, "target", "cell_id", "since");
      break;
    }
    default: {
      // The first short string field says most about an unknown tool.
      for (const v of Object.values(input ?? {})) {
        if (typeof v === "string" && v.trim() && v.length < 300) {
          c.target = firstLine(v);
          break;
        }
      }
      if (!input) c.target = firstLine(raw);
    }
  }
  return c;
}

/** A tool result with the agent's bookkeeping taken off. */
export interface Result {
  text: string;
  failed: boolean;
  /** How long it took, or the exit code when it failed. */
  note: string;
}

const seconds = (s: string) => {
  const v = Number(s);
  return v < 10 ? `${v.toFixed(1)}s` : `${Math.round(v)}s`;
};

export function readResult(text: string, error: boolean): Result {
  const r: Result = { text, failed: error, note: "" };
  let m: RegExpExecArray | null;
  // Codex, code mode: "Script completed\nWall time 0.7 seconds\nOutput:\n\n"
  if ((m = /^Script (completed|failed|running[^\n]*)\nWall time ([\d.]+) seconds\nOutput:\n\n?/.exec(r.text))) {
    r.text = r.text.slice(m[0].length);
    r.note = seconds(m[2]!);
    if (m[1] === "failed") r.failed = true;
  }
  // Codex exec_command: "Chunk ID: …\nWall time: 0.0 seconds\nProcess exited with code 0\nOriginal token count: 9\nOutput:\n"
  else if ((m = /^(?:Chunk ID: \S+\n)?Wall time: ([\d.]+) seconds\n(?:Process exited with code (-?\d+)\n)?(?:Process running with session ID \S+\n)?(?:Original token count: \d+\n)?Output:\n/.exec(r.text))) {
    r.text = r.text.slice(m[0].length);
    r.note = seconds(m[1]!);
    if (m[2] && m[2] !== "0") {
      r.failed = true;
      r.note = tr("退出码 {0}", m[2]);
    }
  }
  // agy run_command: "Created At: …\nCompleted At: …\n" (sometimes twice), "Command exited with code 0.\n\nCommand output:\n"
  else if ((m = /^(?:Created At: (\S+)\nCompleted At: (\S+)\n)+/.exec(r.text))) {
    r.text = r.text.slice(m[0].length);
    const ms = Date.parse(m[2]!) - Date.parse(m[1]!);
    if (ms >= 0) r.note = seconds(String(ms / 1000));
    const code = /^Command exited with code (-?\d+)\.\n\n?(?:Command output:\n)?/.exec(r.text);
    if (code) {
      r.text = r.text.slice(code[0].length);
      if (code[1] !== "0") {
        r.failed = true;
        r.note = tr("退出码 {0}", code[1]);
      }
    }
  }
  // omp bash: "…\n\nWall time: 12.69 seconds" at the end.
  if ((m = /\n*Wall time: ([\d.]+) seconds\s*$/.exec(r.text))) {
    r.text = r.text.slice(0, m.index);
    r.note ||= seconds(m[1]!);
  }
  // agy, as its parser notes a failed command: "[exit 1]"
  if ((m = /\n?\[exit (-?\d+)\]$/.exec(r.text))) {
    r.text = r.text.slice(0, m.index);
    r.failed = true;
    r.note = tr("退出码 {0}", m[1]);
  }
  // Codex code mode: what exec_command returned, as JSON.
  if (r.text.startsWith("{") && r.text.trimEnd().endsWith("}")) {
    try {
      const o = JSON.parse(r.text) as { output?: unknown; exit_code?: unknown; wall_time_seconds?: unknown };
      if (typeof o.output === "string") {
        r.text = o.output;
        if (typeof o.wall_time_seconds === "number") r.note = seconds(String(o.wall_time_seconds));
        if (typeof o.exit_code === "number" && o.exit_code !== 0) {
          r.failed = true;
          r.note = tr("退出码 {0}", o.exit_code);
        }
      }
    } catch {
      // Not JSON after all: show it as it is.
    }
  }
  r.text = r.text.replace(/\r$/gm, "");
  return r;
}
