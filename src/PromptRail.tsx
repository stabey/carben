import { useEffect, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";
import { tr } from "./i18n";
import { Library, type Prompt } from "./mygo";
import { lastAtOrBefore } from "./readerWindow";
import "./promptRail.css";

interface Props {
  sessionId: number;
  body: RefObject<HTMLDivElement | null>;
  start: number;
  end: number;
  onSelect: (seq: number) => void;
  onToast: (text: string) => void;
}

function reveal(nav: HTMLElement, index: number) {
  const tick = nav.children[index] as HTMLElement | undefined;
  if (!tick) return;
  if (tick.offsetTop < nav.scrollTop || tick.offsetTop + tick.offsetHeight > nav.scrollTop + nav.clientHeight) {
    nav.scrollTop = tick.offsetTop - (nav.clientHeight - tick.offsetHeight) / 2;
  }
  return tick;
}

function point(index: number, total: number) {
  return tr("第 {0} 条提问，共 {1} 条", index + 1, total);
}

/** The reader mounts only a window of messages. The rail indexes every prompt. */
export function PromptRail({ sessionId, body, start, end, onSelect, onToast }: Props) {
  const [prompts, setPrompts] = useState<Prompt[]>([]);
  const [current, setCurrent] = useState(0);
  const [preview, setPreview] = useState<{ index: number; y: number } | null>(null);
  const rail = useRef<HTMLElement>(null);

  useEffect(() => {
    let live = true;
    Library.prompts(sessionId)
      .then((rows) => live && setPrompts(rows ?? []))
      .catch(() => live && onToast(tr("无法载入对话大纲")));
    return () => { live = false; };
  }, [sessionId, onToast]);

  useLayoutEffect(() => {
    const el = body.current;
    if (!el || !prompts.length) return;
    const turns = el.querySelectorAll<HTMLElement>(".msg.user");
    const update = () => {
      const edge = el.getBoundingClientRect().top + el.clientHeight / 3 + 2;
      const bottom = el.scrollTop > 0 && el.scrollHeight - el.scrollTop <= el.clientHeight + 1;
      // A page can start in the middle of a reply, with its prompt off-page.
      const i = bottom ? turns.length - 1 : lastAtOrBefore(turns, edge, (m) => m.getBoundingClientRect().top);
      const seq = Number(turns[i]?.dataset.seq ?? start - 1);
      setCurrent(Math.max(0, lastAtOrBefore(prompts, seq, (p) => p.seq)));
    };
    const observer = new ResizeObserver(update);
    observer.observe(el);
    const thread = el.querySelector(".thread");
    if (thread) observer.observe(thread);
    el.addEventListener("scroll", update);
    update();
    return () => {
      observer.disconnect();
      el.removeEventListener("scroll", update);
    };
  }, [body, start, end, prompts]);

  useLayoutEffect(() => {
    if (rail.current) reveal(rail.current, current);
  }, [current, prompts]);

  // Moving the pointer across a long outline updates just the preview.
  const ticks = useMemo(() => {
    function key(e: React.KeyboardEvent, i: number) {
      const next = { ArrowDown: i + 1, ArrowUp: i - 1, Home: 0, End: prompts.length - 1 }[e.key];
      if (next === undefined) {
        if (e.key === "Escape") {
          e.stopPropagation();
          setPreview(null);
        }
        return;
      }
      e.stopPropagation(); // Arrow keys elsewhere switch sessions.
      e.preventDefault();
      if (rail.current) reveal(rail.current, next)?.focus({ preventScroll: true });
    }
    function show(tick: HTMLElement, index: number) {
      const nav = rail.current!;
      setPreview({ index, y: nav.offsetTop + tick.offsetTop + tick.offsetHeight / 2 - nav.scrollTop });
    }
    return prompts.map((p, i) => (
      <button
        key={p.seq}
        className="prompt-tick"
        tabIndex={i === current ? 0 : -1}
        aria-label={point(i, prompts.length) + " · " + p.preview}
        aria-current={i === current ? "location" : undefined}
        onMouseEnter={(e) => show(e.currentTarget, i)}
        onFocus={(e) => show(e.currentTarget, i)}
        onBlur={() => setPreview(null)}
        onKeyDown={(e) => key(e, i)}
        onClick={() => {
          setPreview(null);
          setCurrent(i);
          onSelect(p.seq);
        }}
      />
    ));
  }, [prompts, current, onSelect]);

  if (!prompts.length) return null;
  return (
    <>
      <nav ref={rail} className="prompt-rail" aria-label={tr("对话大纲")} onMouseLeave={() => setPreview(null)}>
        {ticks}
      </nav>
      {preview && (
        <div
          aria-hidden="true"
          className="prompt-preview"
          style={{ top: `clamp(58px, ${preview.y}px, 100% - 58px)` }}
        >
          <small>{point(preview.index, prompts.length)}</small>
          <div>{prompts[preview.index]?.preview}</div>
        </div>
      )}
    </>
  );
}
