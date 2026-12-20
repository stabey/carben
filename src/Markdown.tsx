import { tr } from "./i18n";
import DOMPurify from "dompurify";
import { Marked, type Tokens } from "marked";
import { memo, useMemo } from "react";

const escape = (s: string) => s.replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

const copyIcon =
  '<svg class="icon" viewBox="0 0 16 16" width="14" height="14" aria-hidden="true"><path d="M5.5 5.5h8v8h-8z M10.5 5.5v-3h-8v8h3" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round"/></svg>';

const md = new Marked({
  gfm: true,
  breaks: true,
  renderer: {
    // Fenced code gets its language and a copy button, like the code in a step.
    code({ text, lang }: Tokens.Code) {
      const name = (lang ?? "").split(/\s/, 1)[0] ?? "";
      const label = name ? `<span class="code-lang">${escape(name)}</span>` : "";
      return `<div class="codeblock">${label}<button class="copy-code" title="${tr("复制")}">${copyIcon}</button><pre><code>${escape(text)}</code></pre></div>`;
    },
  },
});

// Links in sessions must never navigate the app's window.
DOMPurify.addHook("afterSanitizeAttributes", (node) => {
  if (node.tagName === "A") {
    node.setAttribute("target", "_blank");
    node.setAttribute("rel", "noreferrer noopener");
  }
});

/** Text of a session rendered as Markdown, with anything active removed. */
export const Markdown = memo(function Markdown({ text }: { text: string }) {
  const html = useMemo(() => {
    const raw = md.parse(text, { async: false });
    return DOMPurify.sanitize(raw, { FORBID_TAGS: ["style", "form", "input", "img"], FORBID_ATTR: ["style"] });
  }, [text]);
  return <div className="md" dangerouslySetInnerHTML={{ __html: html }} />;
});
