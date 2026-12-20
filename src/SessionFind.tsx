import { useEffect, useEffectEvent, useState } from "react";
import { Icon } from "./Icons";
import { tr } from "./i18n";
import { Library } from "./mygo";

interface Props {
  sessionId: number;
  includeContext: boolean;
  inputRef: React.RefObject<HTMLInputElement | null>;
  onFind: (text: string, seq?: number) => void;
  onClose: () => void;
}

/** Keep typing local so the message list only re-renders when results arrive. */
export function SessionFind({ sessionId, includeContext, inputRef, onFind, onClose }: Props) {
  const [input, setInput] = useState("");
  const [hits, setHits] = useState<number[] | null>(null);
  const [index, setIndex] = useState(0);
  const [error, setError] = useState(false);
  const query = input.trim();
  const report = useEffectEvent(onFind);

  useEffect(() => {
    setHits(null);
    setError(false);
    if (!query) {
      report("");
      return;
    }
    let live = true;
    const timer = setTimeout(async () => {
      try {
        const result = await Library.findMessages(sessionId, query, includeContext);
        if (!live) return;
        setIndex(0);
        setHits(result);
        report(query, result[0]);
      } catch {
        if (live) {
          setError(true);
          report("");
        }
      }
    }, 180);
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [query, sessionId, includeContext]);

  const move = (delta: number) => {
    if (!hits?.length) return;
    const next = (index + delta + hits.length) % hits.length;
    setIndex(next);
    onFind(query, hits[next]);
    inputRef.current?.focus();
  };

  return (
    <div className="search-box session-find" role="search" aria-label={tr("在此会话中查找")}>
      <Icon name="search" />
      <input
        autoFocus
        ref={inputRef}
        value={input}
        onChange={(e) => setInput(e.target.value)}
        placeholder={tr("在此会话中查找")}
        aria-label={tr("在此会话中查找")}
        onKeyDown={(e) => {
          if (e.nativeEvent.isComposing || e.key !== "Enter") return;
          e.preventDefault();
          move(e.shiftKey ? -1 : 1);
        }}
      />
      <span role="status" className="num" title={tr("匹配的消息")}>
        {error ? tr("查找失败") : !query ? "" : !hits ? "…" : hits.length ? `${index + 1} / ${hits.length}` : tr("没有匹配项")}
      </span>
      <button disabled={!hits?.length} onClick={() => move(-1)} title={tr("上一条匹配消息")} aria-label={tr("上一条匹配消息")}>
        <Icon name="chevron" className="find-up" />
      </button>
      <button disabled={!hits?.length} onClick={() => move(1)} title={tr("下一条匹配消息")} aria-label={tr("下一条匹配消息")}>
        <Icon name="chevron" className="find-down" />
      </button>
      <button onClick={onClose} title={tr("关闭") + " (Esc)"} aria-label={tr("关闭")}><Icon name="close" /></button>
    </div>
  );
}
