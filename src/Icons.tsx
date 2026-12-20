import carbenLogo from "../docs/logo.svg";
import { agentColors, agentName } from "./format";
import type { Category } from "./tools";

const paths: Record<
  | Category
  | "think"
  | "context"
  | "chevron"
  | "copy"
  | "refresh"
  | "close"
  | "filter"
  | "folder"
  | "server"
  | "home"
  | "list"
  | "arrowRight"
  | "external"
  | "check",
  string
> = {
  shell: "M2.5 3.5h11v9h-11z M5 7l2 1.5L5 10 M8.5 10.5H11",
  script: "M6 4L2.5 8 6 12 M10 4l3.5 4-3.5 4",
  read: "M4 2h5l3 3v9H4z M9 2v3h3",
  edit: "M10.5 2.5l3 3L6 13H3v-3z M9 4l3 3",
  write: "M4 2h5l3 3v9H4z M9 2v3h3 M8 7.5v4 M6 9.5h4",
  search: "M7 3a4 4 0 1 1 0 8a4 4 0 1 1 0-8z M10 10l3.5 3.5",
  web: "M8 2a6 6 0 1 1 0 12A6 6 0 1 1 8 2z M2 8h12 M8 2c2.2 2 2.2 10 0 12 M8 2c-2.2 2-2.2 10 0 12",
  plan: "M2.5 4l1.5 1.5L6.5 3 M2.5 10l1.5 1.5 2.5-2.5 M8.5 4.5H14 M8.5 10.5H14",
  agent: "M3 5.5h10v7.5H3z M8 2.5v3 M6 9h.01 M10 9h.01",
  message: "M2.5 3.5h11v7h-6l-3 3v-3h-2z",
  wait: "M8 2a6 6 0 1 1 0 12A6 6 0 1 1 8 2z M8 5v3l2 1.5",
  other: "M8 2l5.5 3v6L8 14l-5.5-3V5z M2.5 5L8 8l5.5-3 M8 8v6",
  think: "M6 12h4 M6.5 14h3 M8 2a4 4 0 0 0-2.4 7.2c.5.4.8.9.8 1.5v.3h3.2v-.3c0-.6.3-1.1.8-1.5A4 4 0 0 0 8 2z",
  context: "M8 2l6 3-6 3-6-3z M2 8l6 3 6-3 M2 11l6 3 6-3",
  chevron: "M6 4l4 4-4 4",
  copy: "M5.5 5.5h8v8h-8z M10.5 5.5v-3h-8v8h3",
  refresh: "M13.5 8a5.5 5.5 0 1 1-1.4-3.65 M13.5 2.5v2.8h-2.8",
  close: "M4.5 4.5l7 7 M11.5 4.5l-7 7",
  filter: "M2.5 4h11 M4.5 8h7 M6.5 12h3",
  folder: "M2 4.5A1.5 1.5 0 0 1 3.5 3h2.7l1.4 1.5h4.9A1.5 1.5 0 0 1 14 6v6a1.5 1.5 0 0 1-1.5 1.5h-9A1.5 1.5 0 0 1 2 12z",
  server: "M2.5 3.5h11v3.5h-11z M2.5 9h11v3.5h-11z M4.8 5.25h.01 M4.8 10.75h.01",
  home: "M2.5 7.5L8 3l5.5 4.5 M4.2 6.5v6.5h7.6V6.5",
  list: "M5.5 4.5h8 M5.5 8h8 M5.5 11.5h8 M2.8 4.5h.01 M2.8 8h.01 M2.8 11.5h.01",
  arrowRight: "M3.5 8h9 M8.5 4l4 4-4 4",
  external: "M4.5 11.5l7-7 M6 4.5h5.5V10",
  check: "M3.5 8.3l3 3 6-6.5",
};

/** A 14px line icon in the current text color. */
export function Icon({ name, className }: { name: keyof typeof paths; className?: string }) {
  return (
    <svg className={`icon${className ? ` ${className}` : ""}`} viewBox="0 0 16 16" width="14" height="14" aria-hidden="true">
      <path d={paths[name]} fill="none" stroke="currentColor" strokeWidth="1.4" strokeLinecap="round" strokeLinejoin="round" />
    </svg>
  );
}

/** Carben's paper + carbon ink + vermilion stroke "本" emblem. */
export function CarbenLogo({ size = 18, className }: { size?: number; className?: string }) {
  return (
    <img
      className={className ? `carben-logo ${className}` : "carben-logo"}
      src={carbenLogo}
      alt=""
      width={size}
      height={size}
    />
  );
}

// Keep the tool name visible wherever the dot has no adjacent label.
export function AgentIcon({ agent, standalone = false }: { agent: string; standalone?: boolean }) {
  const color = Object.hasOwn(agentColors, agent) ? agentColors[agent] : "var(--muted)";
  const dot = <i className="agent-dot" style={{ background: color }} aria-hidden="true" />;
  return standalone ? <span className="agent-label">{dot}{agentName(agent)}</span> : dot;
}
