import { expect, test } from "bun:test";
import { diffLines } from "./diff";
import { describe, jsCommand, readResult } from "./tools";

test("a diff keeps what is shared and marks the rest", () => {
  const d = diffLines(["a", "b", "c"], ["a", "B", "c", "d"]);
  expect(d.map((l) => l.op + l.text)).toEqual([" a", "-b", "+B", " c", "+d"]);
});

test("long unchanged stretches are cut to a few lines of context", () => {
  const a = Array.from({ length: 30 }, (_, i) => `line ${i}`);
  const b = a.with(15, "changed");
  const d = diffLines(a, b);
  expect(d.filter((l) => l.op === " ").length).toBe(6);
  expect(d.filter((l) => l.op === "…").length).toBe(2);
});

test("each agent's shell tool reads as a command", () => {
  const cases: [string, string][] = [
    ["run_shell_command", '{"command":"go test ./..."}'],
    ["Bash", '{"command":"go test ./...","description":"Run tests"}'],
    ["bash", '{"i":1,"command":"go test ./..."}'],
    ["run_command", '{"CommandLine":"go test ./...","toolSummary":"Run tests"}'],
    ["exec_command", '{"cmd":"go test ./...","workdir":"/w"}'],
  ];
  for (const [name, input] of cases) {
    const c = describe(name, input, "/w");
    expect(c.category).toBe("shell");
    expect(c.target).toBe("go test ./...");
  }
  expect(describe("Bash", '{"command":"ls","description":"List"}', "").label).toBe("List");
});

test("edits from different agents become diffs", () => {
  const openCode = describe("edit", '{"filePath":"/w/x.go","oldString":"a","newString":"b"}', "/w");
  expect([openCode.target, openCode.added, openCode.removed]).toEqual(["x.go", 1, 1]);
  const claude = describe("Edit", '{"file_path":"/w/a.go","old_string":"x := 1","new_string":"x := 2"}', "/w");
  expect(claude.target).toBe("a.go");
  expect([claude.added, claude.removed]).toEqual([1, 1]);
  const agy = describe("edit_file", '{"Path":"/w/b.go","Edits":[{"Target":"a","Replacement":"b\\nc"}]}', "/w");
  expect([agy.added, agy.removed]).toEqual([2, 1]);
  const patch = describe("apply_patch", "*** Begin Patch\n*** Update File: c.go\n@@\n-old\n+new\n+more\n*** End Patch", "/w");
  expect(patch.target).toBe("c.go");
  expect([patch.added, patch.removed]).toEqual([2, 1]);
});

test("plans become checklists", () => {
  const c = describe("mcp__app__update_plan", '{"items":[{"content":"one","status":"completed"},{"content":"two","status":"in_progress"},{"content":"three","status":"pending"}]}', "");
  expect(c.category).toBe("plan");
  expect(c.tool).toBe("app · update_plan");
  expect(c.plan?.map((p) => p.status)).toEqual(["done", "active", "todo"]);
  expect(c.target).toBe("1/3 完成 · two");
});

test("results lose the agent's bookkeeping and keep how they ended", () => {
  expect(readResult("Script completed\nWall time 0.7 seconds\nOutput:\n\nhello", false)).toEqual({ text: "hello", failed: false, note: "0.7s" });
  expect(readResult("Chunk ID: ab12\nWall time: 0.0 seconds\nProcess exited with code 3\nOriginal token count: 4\nOutput:\nno", false)).toEqual({ text: "no", failed: true, note: "退出码 3" });
  expect(readResult("Created At: 2026-11-19T00:23:26+08:00\nCompleted At: 2026-11-19T00:23:28+08:00\nCommand exited with code 0.\n\nCommand output:\nok\r", false)).toEqual({ text: "ok", failed: false, note: "2.0s" });
  expect(readResult("done\n\nWall time: 12.69 seconds", false)).toEqual({ text: "done", failed: false, note: "13s" });
  expect(readResult("oops\n[exit 2]", false)).toEqual({ text: "oops", failed: true, note: "退出码 2" });
});

test("Codex scripts that run one command read as that command", () => {
  const c = describe("exec", 'text(await tools.exec_command({cmd:"git status --short && ls \\"a b\\"", workdir: "/w"}))', "/w");
  expect(c.category).toBe("shell");
  expect(c.command).toBe('git status --short && ls "a b"');
  const many = describe("exec", "const a = await tools.exec_command({cmd:'ls'});\nconst b = await tools.exec_command({cmd:'pwd'});", "");
  expect(many.category).toBe("script");
  expect(many.target).toBe("ls");
  expect(describe("exec", 'text(await tools.exec_command({cmd:"a"})); text(await tools.exec_command({cmd:"b"}))', "").category).toBe("script");
  expect(describe("exec", "text((await tools.exec_command({cmd:`cat a.txt` })).output)", "").command).toBe("cat a.txt");
  expect(describe("exec", 'text((await tools.exec_command({cmd:`echo $HOME`})).output, {response_length:"short"})', "").command).toBe("echo $HOME");
  const patch = describe("exec", "text(await tools.apply_patch(`*** Begin Patch\n*** Update File: a.js\n@@\n-x\n+y\n*** End Patch`))", "");
  expect([patch.category, patch.target, patch.added, patch.removed]).toEqual(["edit", "a.js", 1, 1]);
  expect(jsCommand("tools.exec_command({cmd:`echo \\`hi\\``})")).toBe("echo `hi`");
  expect(readResult('{"chunk_id":"a","wall_time_seconds":0.2,"exit_code":1,"output":"no match\\n"}', false)).toEqual({ text: "no match\n", failed: true, note: "退出码 1" });
});
