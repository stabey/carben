import { expect, test } from "bun:test";
import { messages, translate } from "./i18n";

test("language changes reorder counts and use the right English noun", () => {
  const key = "跨 {0} 台机器 · 共 {1} 个会话";
  expect(translate("zh-CN", key, 1, 2)).toBe("跨 1 台机器 · 共 2 个会话");
  expect(translate("en-US", key, 1, 2)).toBe("2 sessions across 1 machine");
  expect(translate("en-US", key, 2, 1)).toBe("1 session across 2 machines");
  expect(translate("en-US", "{0} 个会话", 0)).toBe("0 sessions");
});

test("interpolation treats user text as literal data", () => {
  const value = "项目/{0}/$&{1:one:many}";
  expect(translate("en-US", "索引出错：{0}", value)).toBe("Indexing failed: " + value);
});

test("English translations keep every value from the original UI text", () => {
  const fields = (s: string) => s.match(/\{\d+\}/g)?.sort() ?? [];
  for (const [key, en] of Object.entries(messages)) {
    expect(fields(en), key).toEqual(fields(key));
  }
});
