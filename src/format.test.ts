import { describe, expect, test } from "bun:test";
import { needles, projectName, projectRange, usd, workspaceLabels } from "./format";

test("project stats retain exact session bounds even when navigation props are cleared", () => {
  const now = new Date(2026, 11, 20, 14, 30);
  expect(projectRange(0, 0, now)).toBe("all");
  expect(projectRange(+new Date(2026, 10, 21), 0, now)).toBe("30");
  expect(projectRange(+new Date(2026, 11, 14), 0, now)).toBe("7");
  const since = +new Date(2026, 11, 14, 13);
  const until = since + 3600_000;
  expect(projectRange(since, until, now)).toEqual({since, until});
  expect(projectRange(since, 0, now)).toEqual({since, until: 0});
});

describe("projectName", () => {
  test("extracts folder name for Windows and POSIX paths", () => {
    expect(projectName("")).toBe("");
    expect(projectName("/")).toBe("/");
    expect(projectName("D:\\")).toBe("D:\\");
    expect(projectName("c:/")).toBe("C:\\");
    expect(projectName("D:\\carben")).toBe("carben");
    expect(projectName("C:\\Users\\ada\\work\\app\\")).toBe("app");
    expect(projectName("/Users/ada/carben")).toBe("carben");
  });
});

describe("workspaceLabels", () => {
  test("shows only folder names when unique and adds parent hints on collision", () => {
    const labels = workspaceLabels([
      "D:\\carben",
      "C:\\Users\\ada\\Desktop\\demo",
      "D:\\work\\client-a\\web",
      "D:\\work\\client-b\\web",
      "C:\\app",
      "D:\\app",
      "/Users/ada/other",
    ]);
    expect(labels.get("D:\\carben")).toEqual({ name: "carben", hint: "" });
    expect(labels.get("C:\\Users\\ada\\Desktop\\demo")).toEqual({ name: "demo", hint: "" });
    expect(labels.get("/Users/ada/other")).toEqual({ name: "other", hint: "" });
    expect(labels.get("D:\\work\\client-a\\web")).toEqual({ name: "web", hint: "client-a" });
    expect(labels.get("D:\\work\\client-b\\web")).toEqual({ name: "web", hint: "client-b" });
    expect(labels.get("C:\\app")).toEqual({ name: "app", hint: "C:" });
    expect(labels.get("D:\\app")).toEqual({ name: "app", hint: "D:" });
  });

  test("walks up parent segments when immediate parents also match", () => {
    const labels = workspaceLabels([
      "/work/alpha/packages/ui",
      "/work/beta/packages/ui",
    ]);
    expect(labels.get("/work/alpha/packages/ui")).toEqual({ name: "ui", hint: "alpha/packages" });
    expect(labels.get("/work/beta/packages/ui")).toEqual({ name: "ui", hint: "beta/packages" });
  });
});

describe("needles", () => {
  test("splits mixed CJK/ASCII tokens and adds bigrams for 4+ char CJK compounds", () => {
    expect(needles("windows无边框")).toEqual(["windows", "无边框"]);
    const ns = needles("侧边栏滚动条");
    expect(ns[0]).toBe("侧边栏滚动条");
    expect(ns).toContain("侧边");
    expect(ns).toContain("边栏");
    expect(ns).toContain("滚动");
    expect(ns).toContain("动条");
  });
});

describe("usd", () => {
  test("formats USD amounts cleanly across scales", () => {
    expect(usd(0)).toBe("$0");
    expect(usd(0.0042)).toBe("<$0.01");
    expect(usd(0.0042, true)).toBe("$0.0042");
    expect(usd(1.854)).toBe("$1.85");
    expect(usd(142.5)).toBe("$142.5");
    expect(usd(142.0)).toBe("$142");
    expect(usd(1240.4)).toBe("$1,240");
  });
});
