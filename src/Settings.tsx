import { tr, displayLocale } from "./i18n";
import { useEffect, useMemo, useState } from "react";
import { isMyGo, runtime } from "mygo-runtime";
import { AgentIcon, Icon } from "./Icons";
import { agentName, bytes, when } from "./format";
import { Desktop, Library, Nodes, type AgentFiles, type ModelPrice, type NodeStatus, type PricingStatus, type Progress, type Source, type Status } from "./mygo";

const errorText = (e: unknown) => String(e instanceof Error ? e.message : e);

type NodeKind = "ssh" | "wsl";

interface Props {
  status: Status | null;
  progress: Progress | null;
  nodes: NodeStatus[];
  onRefresh: () => void;
}

/** Unified settings page: remote SSH / local WSL nodes, local sources & index, and preferences. */
export function SettingsView({ status, progress, nodes, onRefresh }: Props) {
  const [sources, setSources] = useState<Source[]>([]);
  const [wslDistros, setWslDistros] = useState<string[]>([]);
  const [pricing, setPricing] = useState<PricingStatus | null>(null);
  const [pricingBusy, setPricingBusy] = useState(false);
  const [pricingErr, setPricingErr] = useState("");
  const [priceForm, setPriceForm] = useState<{ model: string; input: string; cacheRead: string; cacheWrite: string; output: string } | null>(null);
  const [editing, setEditing] = useState<{ mode: "add"; kind: NodeKind } | { mode: "edit"; node: NodeStatus } | null>(null);
  const [confirm, setConfirm] = useState("");
  const [error, setError] = useState("");
  const [language, setLanguage] = useState("");
  const [closeToTray, setCloseToTray] = useState(true);

  const isWin = (isMyGo() && runtime().platform === "win32") || status?.platform === "windows";

  useEffect(() => {
    let live = true;
    void Desktop.language().then((v) => live && setLanguage(v)).catch(() => {});
    void Desktop.closeToTray()
      .then((v) => live && setCloseToTray(v))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, []);

  const toggleCloseToTray = async (next: boolean) => {
    setCloseToTray(next);
    try {
      await Desktop.setCloseToTray(next);
    } catch (e) {
      setCloseToTray(!next);
      setError(errorText(e));
    }
  };

  useEffect(() => {
    let live = true;
    void Library.sources()
      .then((list) => live && setSources(list ?? []))
      .catch(() => {});
    void Library.pricingStatus()
      .then((ps) => live && setPricing(ps))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [status?.lastRun, nodes.length]);

  useEffect(() => {
    if (!isWin) return;
    let live = true;
    void Nodes.wslDistros()
      .then((list) => live && setWslDistros(list ?? []))
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [isWin]);

  const localSources = useMemo(() => sources.filter((s) => s.host === "local"), [sources]);
  const allSyncing = nodes.length > 0 && nodes.every((n) => n.syncing);

  const remove = async (name: string) => {
    setConfirm("");
    setError("");
    try {
      await Nodes.remove(name);
    } catch (e) {
      setError(errorText(e));
    }
  };

  const syncPricing = async () => {
    setPricingBusy(true);
    setPricingErr("");
    try {
      const ps = await Library.syncPricing();
      setPricing(ps);
    } catch (e) {
      setPricingErr(errorText(e));
    } finally {
      setPricingBusy(false);
    }
  };

  const openPriceForm = (p?: Partial<ModelPrice>) => {
    setPricingErr("");
    setPriceForm({
      model: p?.model ?? "",
      input: p?.input !== undefined ? String(p.input) : "",
      cacheRead: p?.cacheRead !== undefined ? String(p.cacheRead) : "",
      cacheWrite: p?.cacheWrite !== undefined ? String(p.cacheWrite) : "",
      output: p?.output !== undefined ? String(p.output) : "",
    });
  };

  const savePrice = async () => {
    if (!priceForm) return;
    const inp = Number(priceForm.input || 0);
    const out = Number(priceForm.output || 0);
    const cr = priceForm.cacheRead.trim() === "" ? inp : Number(priceForm.cacheRead);
    const cw = priceForm.cacheWrite.trim() === "" ? inp : Number(priceForm.cacheWrite);
    setPricingBusy(true);
    setPricingErr("");
    try {
      const ps = await Library.saveModelPrice({
        model: priceForm.model.trim(),
        input: inp,
        cacheRead: cr,
        cacheWrite: cw,
        output: out,
      });
      setPricing(ps);
      setPriceForm(null);
    } catch (e) {
      setPricingErr(errorText(e));
    } finally {
      setPricingBusy(false);
    }
  };

  const removePrice = async (modelName: string) => {
    setPricingBusy(true);
    setPricingErr("");
    try {
      const ps = await Library.removeModelPrice(modelName);
      setPricing(ps);
    } catch (e) {
      setPricingErr(errorText(e));
    } finally {
      setPricingBusy(false);
    }
  };

  let indexText = tr("正在打开…");
  if (progress && progress.total > 0) indexText = tr("索引中 {0}/{1}", progress.done, progress.total);
  else if (progress) indexText = tr("扫描中…");
  else if (status?.lastError) indexText = tr("索引出错：{0}", status.lastError);
  else if (status?.lastRun) indexText = tr("已更新于 {0}", when(status.lastRun));
  else if (status?.ready) indexText = tr("等待索引");

  return (
    <div className="settings">
      <div className="settings-inner">
        <div className="settings-head">
          <h2>{tr("设置")}</h2>
          <label className="language-choice">
            {tr("语言")}
            <select
              value={language}
              onChange={async (event) => {
                const next = event.target.value;
                try {
                  await Desktop.setLanguage(next);
                  setLanguage(next);
                } catch (e) {
                  setError(errorText(e));
                }
              }}
            >
              <option value="">{tr("跟随系统")}</option>
              <option value="zh-Hans">简体中文</option>
              <option value="en">English</option>
            </select>
          </label>
        </div>

        <div className="settings-body">
          <section className="card">
            <div className="card-head">
              <div>
                <h3>{tr("节点")}</h3>
                <p className="sub">
                  {isWin
                    ? tr("同步本机 WSL 或其他机器（SSH）上的会话到本机，离线也能搜索和阅读")
                    : tr("通过 SSH 免密把其他机器上的会话镜像到本机，离线也能搜索和阅读")}
                </p>
              </div>
              <div className="card-actions">
                {nodes.length > 1 && (
                  <button className="secondary" disabled={allSyncing} onClick={() => void Nodes.sync("")}>
                    {tr("全部同步")}
                  </button>
                )}
                {isWin && (
                  <button className="secondary" onClick={() => setEditing({ mode: "add", kind: "wsl" })}>
                    {tr("+ 添加 WSL")}
                  </button>
                )}
                <button className="primary" onClick={() => setEditing({ mode: "add", kind: "ssh" })}>
                  {isWin ? tr("+ 添加 SSH") : tr("+ 添加节点")}
                </button>
              </div>
            </div>

            {error && <div className="node-error">{error}</div>}

            {nodes.length === 0 ? (
              <div className="settings-empty">
                {isWin
                  ? tr("还没有添加节点。可以添加本机 WSL 发行版，或通过 SSH 同步其他机器上的会话。")
                  : tr("还没有添加远端节点。点击右上角「+ 添加节点」即可通过 SSH 自动增量同步其他机器的会话。")}
              </div>
            ) : (
              <div className="node-list">
                {nodes.map((n) => (
                  <div key={n.name} className="node-card">
                    <div className="node-card-main">
                      <div className="node-card-title">
                        <span className="node-name">{n.name}</span>
                        <code className="chip">{n.wsl ? `wsl ${n.wsl}` : `ssh ${n.ssh}`}</code>
                        {n.agents.length === 0 ? (
                          <span className="node-agents">{tr("全部 agent")}</span>
                        ) : (
                          <span className="node-agents">
                            {n.agents.map((a) => (
                              <span key={a} className="agent-tag">
                                <AgentIcon agent={a} />
                                {agentName(a)}
                              </span>
                            ))}
                          </span>
                        )}
                      </div>
                      <NodeState n={n} />
                    </div>
                    <div className="node-card-actions">
                      {confirm === n.name ? (
                        <>
                          <button className="ghost-btn danger" onClick={() => void remove(n.name)}>
                            {tr("确认移除")}
                          </button>
                          <button className="ghost-btn" onClick={() => setConfirm("")}>
                            {tr("取消")}
                          </button>
                        </>
                      ) : (
                        <>
                          <button className="secondary" disabled={n.syncing} onClick={() => void Nodes.sync(n.name)}>
                            {n.syncing ? tr("同步中…") : tr("同步")}
                          </button>
                          <button className="secondary" onClick={() => setEditing({ mode: "edit", node: n })}>
                            {tr("编辑")}
                          </button>
                          <button className="ghost-btn danger" onClick={() => setConfirm(n.name)}>
                            {tr("移除")}
                          </button>
                        </>
                      )}
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section className="card">
            <div className="card-head">
              <div>
                <h3>{tr("本机索引与来源")}</h3>
                <p className="sub">{indexText}</p>
              </div>
              <div className="card-actions">
                <button className="secondary" disabled={!!progress} onClick={onRefresh}>
                  {tr("重新扫描")}
                </button>
              </div>
            </div>

            {status?.database && (
              <div className="kv-row">
                <span className="kv-label">{tr("索引库")}</span>
                <code className="kv-value" title={status.database}>
                  {status.database}
                </code>
              </div>
            )}

            {localSources.length > 0 && (
              <div className="source-list">
                {localSources.map((s) => (
                  <div key={s.id} className="source-row">
                    <span className="source-agent">
                      <AgentIcon agent={s.agent} />
                      {agentName(s.agent)}
                    </span>
                    <code className="source-path" title={s.root}>
                      {s.root}
                    </code>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section className="card">
            <div className="card-head">
              <div>
                <h3>{tr("API 计价")}</h3>
                <p className="sub">
                  {pricing
                    ? pricing.updatedAt > 0
                      ? tr("已从 {0} 更新于 {1} · 共 {2} 条模型规则（USD）", pricing.source, when(pricing.updatedAt), pricing.modelCount.toLocaleString(displayLocale))
                      : tr("内置离线价格表 · 共 {0} 条模型规则（含历史调价与 Fast/Flex 档位，USD）", pricing.modelCount.toLocaleString(displayLocale))
                    : tr("按各模型官方 API 单价估算费用（USD）")}
                </p>
              </div>
              <div className="card-actions">
                <button className="secondary" disabled={pricingBusy} onClick={() => (priceForm ? setPriceForm(null) : openPriceForm())}>
                  {priceForm ? tr("收起表单") : tr("+ 自定义单价")}
                </button>
                <button className="secondary" disabled={pricingBusy} onClick={() => void syncPricing()}>
                  {pricingBusy ? tr("更新中…") : tr("更新价格表")}
                </button>
              </div>
            </div>

            {pricingErr && <div className="node-error">{pricingErr}</div>}

            {pricing && pricing.unpricedModels.length > 0 && (
              <div className="unpriced-bar">
                <span>{tr("未匹配单价的模型（点击配置）：")}</span>
                <div className="distro-pills">
                  {pricing.unpricedModels.slice(0, 12).map((m) => (
                    <button key={m} type="button" className="pill" onClick={() => openPriceForm({ model: m })}>
                      {m}
                    </button>
                  ))}
                </div>
              </div>
            )}

            {priceForm && (
              <div className="price-form">
                <label className="field">
                  <span>{tr("模型名称（支持末尾 * 前缀匹配，如 my-model-*）")}</span>
                  <input
                    value={priceForm.model}
                    onChange={(e) => setPriceForm({ ...priceForm, model: e.target.value })}
                    placeholder={tr("例如 claude-opus-4-6 或 internal-*")}
                    spellCheck={false}
                  />
                </label>
                <div className="price-grid">
                  <label className="field">
                    <span>{tr("新输入 ($/1M)")}</span>
                    <input
                      type="number"
                      step="any"
                      min={0}
                      value={priceForm.input}
                      onChange={(e) => setPriceForm({ ...priceForm, input: e.target.value })}
                      placeholder="3"
                    />
                  </label>
                  <label className="field">
                    <span>{tr("缓存读 ($/1M)")}</span>
                    <input
                      type="number"
                      step="any"
                      min={0}
                      value={priceForm.cacheRead}
                      onChange={(e) => setPriceForm({ ...priceForm, cacheRead: e.target.value })}
                      placeholder={tr("留空同输入")}
                    />
                  </label>
                  <label className="field">
                    <span>{tr("缓存写 ($/1M)")}</span>
                    <input
                      type="number"
                      step="any"
                      min={0}
                      value={priceForm.cacheWrite}
                      onChange={(e) => setPriceForm({ ...priceForm, cacheWrite: e.target.value })}
                      placeholder={tr("留空同输入")}
                    />
                  </label>
                  <label className="field">
                    <span>{tr("输出 ($/1M)")}</span>
                    <input
                      type="number"
                      step="any"
                      min={0}
                      value={priceForm.output}
                      onChange={(e) => setPriceForm({ ...priceForm, output: e.target.value })}
                      placeholder="15"
                    />
                  </label>
                </div>
                <div className="actions">
                  <button className="ghost-btn" onClick={() => setPriceForm(null)}>
                    {tr("取消")}
                  </button>
                  <button className="primary" disabled={!priceForm.model.trim() || pricingBusy} onClick={() => void savePrice()}>
                    {tr("保存单价")}
                  </button>
                </div>
              </div>
            )}

            {pricing && pricing.overrides.length > 0 && (
              <div className="price-list">
                {pricing.overrides.map((p) => (
                  <div key={p.model} className="price-row">
                    <code className="price-model" title={p.model}>
                      {p.model}
                    </code>
                    <span className="price-rates num">
                      {tr("入 $")}{p.input} {tr("· 缓读 $")}{p.cacheRead} {tr("· 缓写 $")}{p.cacheWrite} {tr("· 出 $")}{p.output} / 1M
                    </span>
                    <div className="price-actions">
                      <button className="ghost-btn xs" onClick={() => openPriceForm(p)}>
                        {tr("编辑")}
                      </button>
                      <button className="ghost-btn xs danger" disabled={pricingBusy} onClick={() => void removePrice(p.model)}>
                        {tr("删除")}
                      </button>
                    </div>
                  </div>
                ))}
              </div>
            )}
          </section>

          <section className="card">
            <div className="card-head single">
              <div>
                <h3>{tr("关闭窗口时留在托盘")}</h3>
                <p className="sub">
                  {isWin
                    ? tr("点关闭按钮时隐藏到系统托盘，后台继续同步节点与监听会话")
                    : tr("关闭主窗口时保留顶部菜单栏图标，后台继续同步节点与监听会话")}
                </p>
              </div>
              <div className="seg" role="radiogroup" aria-label={tr("关闭窗口时留在托盘")}>
                {([true, false] as const).map((v) => (
                  <button key={String(v)} role="radio" aria-checked={closeToTray === v} className={closeToTray === v ? "on" : ""} onClick={() => void toggleCloseToTray(v)}>
                    {v ? tr("开") : tr("关")}
                  </button>
                ))}
              </div>
            </div>
          </section>
        </div>
      </div>

      {editing && (
        <NodeDialog
          isWin={isWin}
          existingNodes={nodes}
          wslDistros={wslDistros}
          defaultKind={editing.mode === "edit" ? (editing.node.wsl ? "wsl" : "ssh") : editing.kind}
          initial={editing.mode === "edit" ? editing.node : undefined}
          onClose={() => setEditing(null)}
        />
      )}
    </div>
  );
}

function NodeState({ n }: { n: NodeStatus }) {
  if (n.syncing) {
    const p = n.progress;
    const text = p.phase === "fetch" && p.total > 0 ? tr("复制 {0}/{1} · {2}", p.done, p.total, bytes(p.bytes)) : tr("列出文件…");
    return <div className="node-state">{text}</div>;
  }
  if (n.lastError) {
    return (
      <div className="node-state node-error" title={n.lastError}>
        {n.lastError}
      </div>
    );
  }
  if (!n.lastSync) return <div className="node-state">{tr("未同步")}</div>;
  const files = n.lastStats.files ? " " + tr("· {0} 个文件", n.lastStats.files) : "";
  return (
    <div className="node-state">
      {tr("同步于")} {when(n.lastSync)}
      {files}
    </div>
  );
}

/** A node's name from its target: the host or WSL distro, in plain characters. */
function nameFor(target: string): string {
  const host = target.split("@").pop() ?? "";
  return host
    .replace(/[^A-Za-z0-9._-]+/g, "-")
    .replace(/^[^A-Za-z0-9]+/, "")
    .slice(0, 63);
}

function NodeDialog({
  isWin,
  existingNodes,
  wslDistros,
  defaultKind,
  initial,
  onClose,
}: {
  isWin: boolean;
  existingNodes: NodeStatus[];
  wslDistros: string[];
  defaultKind: NodeKind;
  initial?: NodeStatus;
  onClose: () => void;
}) {
  const isEdit = !!initial;
  const [kind, setKind] = useState<NodeKind>(defaultKind);
  const [hosts, setHosts] = useState<string[]>([]);
  const [distros, setDistros] = useState<string[]>(wslDistros);
  const [ssh, setSSH] = useState(initial?.ssh ?? "");
  const [wsl, setWSL] = useState(() => {
    if (initial?.wsl) return initial.wsl;
    if (defaultKind !== "wsl") return "";
    const used = new Set(existingNodes.map((n) => n.wsl.toLowerCase()).filter(Boolean));
    return wslDistros.find((d) => !used.has(d.toLowerCase())) ?? wslDistros[0] ?? "";
  });
  const [name, setName] = useState(initial?.name ?? "");
  const [probe, setProbe] = useState<AgentFiles[] | null>(null);
  const [chosen, setChosen] = useState<string[]>(initial?.agents ?? []);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");

  useEffect(() => {
    void Nodes.sshHosts().then(setHosts);
  }, []);

  useEffect(() => {
    if (!isWin) return;
    let live = true;
    void Nodes.wslDistros()
      .then((list) => {
        if (!live || !list) return;
        setDistros(list);
        setWSL((cur) => {
          if (cur || isEdit) return cur;
          const used = new Set(existingNodes.map((n) => n.wsl.toLowerCase()).filter(Boolean));
          return list.find((d) => !used.has(d.toLowerCase())) ?? list[0] ?? "";
        });
      })
      .catch(() => {});
    return () => {
      live = false;
    };
  }, [isWin, isEdit, existingNodes]);

  const target = kind === "wsl" ? wsl : ssh;
  const finalName = name || nameFor(target);
  const existingNames = useMemo(() => existingNodes.map((n) => n.name), [existingNodes]);
  const taken = useMemo(
    () => !isEdit && existingNames.some((e) => e.toLowerCase() === finalName.toLowerCase()),
    [existingNames, finalName, isEdit],
  );

  const switchKind = (next: NodeKind) => {
    if (next === kind) return;
    setKind(next);
    setProbe(null);
    setError("");
    if (next === "wsl" && !wsl) {
      const used = new Set(existingNodes.map((n) => n.wsl.toLowerCase()).filter(Boolean));
      setWSL(distros.find((d) => !used.has(d.toLowerCase())) ?? distros[0] ?? "");
    }
  };

  const check = async () => {
    setBusy("check");
    setError("");
    setProbe(null);
    try {
      const counts = kind === "wsl" ? await Nodes.probeWSL(wsl.trim()) : await Nodes.probe(ssh.trim());
      setProbe(counts);
      if (initial && initial.agents.length > 0) {
        setChosen(initial.agents);
      } else {
        setChosen(counts.filter((c) => c.files > 0).map((c) => c.agent));
      }
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy("");
    }
  };

  const save = async () => {
    setBusy("save");
    setError("");
    try {
      // Every agent chosen is the same as none: all, including any added later.
      const agents = probe ? (chosen.length < probe.length ? chosen : []) : initial?.agents ?? [];
      await Nodes.save(
        kind === "wsl"
          ? { name: finalName, ssh: "", wsl: wsl.trim(), agents }
          : { name: finalName, ssh: ssh.trim(), wsl: "", agents },
      );
      onClose();
    } catch (e) {
      setError(errorText(e));
      setBusy("");
    }
  };

  return (
    <div className="overlay" onClick={onClose}>
      <div className="dialog" onClick={(e) => e.stopPropagation()} onKeyDown={(e) => e.key === "Escape" && onClose()}>
        <div className="dialog-head">
          <h2>{isEdit ? tr("编辑节点 · {0}", initial.name) : kind === "wsl" ? tr("添加本机 WSL") : tr("添加节点")}</h2>
          {!isEdit && (isWin || defaultKind === "wsl") && (
            <div className="seg" role="radiogroup" aria-label={tr("节点类型")}>
              {(
                [
                  ["wsl", tr("本机 WSL")],
                  ["ssh", tr("SSH 远端")],
                ] as const
              ).map(([k, label]) => (
                <button key={k} role="radio" aria-checked={kind === k} className={kind === k ? "on" : ""} onClick={() => switchKind(k)}>
                  {label}
                </button>
              ))}
            </div>
          )}
        </div>

        {kind === "wsl" ? (
          <>
            <p className="hint">{tr("通过本机 wsl.exe 将 WSL 发行版中的会话镜像到 Carben，离线也能搜索和阅读；恢复命令使用 wsl -d 直接进入对应目录。")}</p>
            {distros.length > 0 && (
              <div className="distro-pills" role="group" aria-label={tr("已安装的 WSL 发行版")}>
                {distros.map((d) => (
                  <button
                    key={d}
                    type="button"
                    className={`pill${wsl === d ? " on" : ""}`}
                    onClick={() => {
                      setWSL(d);
                      setProbe(null);
                    }}
                  >
                    {d}
                  </button>
                ))}
              </div>
            )}
            <label className="field">
              <span>{tr("WSL 发行版")}</span>
              <input
                list="wsl-distros"
                value={wsl}
                autoFocus
                spellCheck={false}
                placeholder={tr("发行版名称（如 Ubuntu），或 user@发行版")}
                onChange={(e) => {
                  setWSL(e.target.value);
                  setProbe(null);
                }}
                onKeyDown={(e) => e.key === "Enter" && wsl.trim() && void check()}
              />
              <datalist id="wsl-distros">
                {distros.map((d) => (
                  <option key={d} value={d} />
                ))}
              </datalist>
            </label>
          </>
        ) : (
          <>
            <p className="hint">{tr("通过 ssh 把另一台机器上的会话复制到本机来搜索。只用密钥和 ssh-agent 登录，先在终端里 ssh 过一次，确认能免密连上。")}</p>
            <label className="field">
              <span>{tr("ssh 目标")}</span>
              <input
                list="ssh-hosts"
                value={ssh}
                autoFocus
                spellCheck={false}
                placeholder={tr("~/.ssh/config 里的 Host，或 user@host")}
                onChange={(e) => {
                  setSSH(e.target.value);
                  setProbe(null);
                }}
                onKeyDown={(e) => e.key === "Enter" && ssh.trim() && void check()}
              />
              <datalist id="ssh-hosts">
                {hosts.map((h) => (
                  <option key={h} value={h} />
                ))}
              </datalist>
            </label>
          </>
        )}

        <label className="field">
          <span>{tr("名称")}</span>
          <input
            value={name}
            disabled={isEdit}
            spellCheck={false}
            placeholder={nameFor(target) || tr("列表里显示的名字")}
            onChange={(e) => setName(e.target.value)}
          />
        </label>
        {taken && <div className="hint">{tr("已有同名节点，保存会替换它的设置。")}</div>}
        {probe && (
          <div className="probe">
            {probe.map((c) => {
              const on = chosen.includes(c.agent);
              return (
                <label key={c.agent} className={`facet${on ? " on" : ""}`}>
                  <input
                    className="sr-only"
                    type="checkbox"
                    checked={on}
                    onChange={(e) => setChosen((ch) => (e.target.checked ? [...ch, c.agent] : ch.filter((a) => a !== c.agent)))}
                  />
                  <span className={`facet-box${on ? " on" : ""}`} aria-hidden="true">
                    {on && <Icon name="check" />}
                  </span>
                  <AgentIcon agent={c.agent} />
                  <span>{agentName(c.agent)}</span>
                  <em className="num">
                    {tr("{0} 个文件 · {1}", c.files, bytes(c.bytes))}
                  </em>
                </label>
              );
            })}
          </div>
        )}
        {error && <div className="node-error">{error}</div>}
        <div className="actions">
          <button className="ghost-btn" onClick={onClose}>
            {tr("取消")}
          </button>
          <button className="secondary" disabled={!target.trim() || !!busy} onClick={() => void check()}>
            {busy === "check" ? tr("检查中…") : tr("检查")}
          </button>
          <button className="primary" disabled={!target.trim() || !finalName || !!busy || (probe !== null && chosen.length === 0)} onClick={() => void save()}>
            {busy === "save" ? tr("保存中…") : tr("保存并同步")}
          </button>
        </div>
      </div>
    </div>
  );
}
