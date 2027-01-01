import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, Pencil, Plus, Send, Terminal, Trash2 } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { useBlocker, useNavigate, useParams, useSearchParams } from "react-router";
import { toast } from "sonner";
import type { ApiError, Project } from "../api";
import { CopyButton } from "../endpoint";
import { catchesAll, plural, ruleLabel } from "../lib";
import { Missing, useShell } from "../shell";
import { Button, Confirm, IconButton } from "../ui";
import { sockets, socketUrl, type Rule, type SocketDetail, type SocketEndpoint } from "./api";
import { Connections } from "./connections";
import { RuleEditor } from "./editor";
import { SendDialog } from "./send";
import { SocketDialog } from "./sidebar";

export function SocketPage() {
  const { project } = useShell();
  const id = Number(useParams().eid);
  const query = useQuery({ queryKey: ["socket", id], queryFn: () => sockets.endpoint(id) });

  if (query.isError && (query.error as ApiError).status === 404) return <Missing />;
  if (query.isError && !query.data) return <p className="p-6 text-danger">{query.error.message}</p>;
  if (!query.data || !project) return null;
  if (query.data.projectId !== project.id) return <Missing />;
  return <SocketView key={id} project={project} endpoint={query.data} />;
}

const PHASES = [
  { heading: "Connecting", has: (r: Rule) => r.on !== "message" },
  { heading: "Messages", has: (r: Rule) => r.on === "message" },
];

function SocketView({ project, endpoint }: { project: Project; endpoint: SocketDetail }) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const [dialog, setDialog] = useState<"edit" | "delete" | "send" | null>(null);
  const [moving, setMoving] = useState(false);

  const { rules } = endpoint;
  const showLog = search.get("tab") === "connections";
  const isNew = search.get("r") === "new";
  const phases = PHASES.map((p) => ({ heading: p.heading, rules: rules.filter(p.has) }));
  const selected = isNew ? undefined : (rules.find((r) => r.id === Number(search.get("r"))) ?? phases[1].rules[0] ?? rules[0]);
  /** The rule above r that always matches, so that r is never used. */
  const hiddenBy = (r: Rule) => {
    const group = phases.find((p) => p.rules.includes(r))!.rules;
    return group.slice(0, group.indexOf(r)).find(catchesAll);
  };

  // Pauses by itself while the tab is in the background.
  const connections = useQuery({ queryKey: ["socket-connections", endpoint.id], queryFn: () => sockets.connections(endpoint.id), refetchInterval: 1500 });
  const open = connections.data?.filter((c) => c.open) ?? [];

  // A ref, so that saving can clear it and navigate within the same tick.
  const dirty = useRef(false);
  const setDirty = useCallback((d: boolean) => void (dirty.current = d), []);
  const blocker = useBlocker(({ currentLocation: a, nextLocation: b }) => dirty.current && a.pathname + a.search !== b.pathname + b.search);
  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => dirty.current && e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, []);

  const refresh = () => client.invalidateQueries({ queryKey: ["socket", endpoint.id] });
  const select = (r: number | "new", replace = false) => setSearch({ r: String(r) }, { replace });

  const move = async (group: Rule[], index: number, by: number) => {
    const moved = [...group];
    [moved[index], moved[index + by]] = [moved[index + by], moved[index]];
    setMoving(true);
    try {
      await sockets.reorder(endpoint.id, phases.flatMap((p) => (p.rules === group ? moved : p.rules)).map((r) => r.id));
    } catch (e) {
      toast.error((e as Error).message);
    }
    await refresh();
    setMoving(false);
  };

  const url = socketUrl(project.name, endpoint.path);
  const tab = "-mb-px border-b-2 border-transparent px-1 py-2 text-muted transition-colors hover:text-ink aria-selected:border-accent aria-selected:text-ink";

  return (
    <div className="relative flex h-full flex-col overflow-y-auto lg:overflow-hidden">
      <header className="border-b border-line px-4 pt-3 lg:px-6">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <div className="min-w-0 flex-1 basis-64">
            <h1 className="flex items-baseline gap-2.5 font-mono text-base">
              <span className="text-muted">WS</span>
              <span className="min-w-0 font-medium break-all">{endpoint.path}</span>
            </h1>
            <p className="mt-0.5 truncate font-mono text-xs text-faint" title={url}>
              {url}
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-1">
            <Button variant="primary" disabled={open.length === 0} title={open.length === 0 ? "Nobody is connected right now" : undefined} onClick={() => setDialog("send")}>
              <Send size={14} /> Send now
            </Button>
            <CopyButton text={url}>URL</CopyButton>
            <CopyButton text={`npx wscat -c '${url.replace(/\{[^/}]+\}/g, "1")}'`} icon={<Terminal size={14} />}>
              wscat
            </CopyButton>
            <IconButton label="Edit path" onClick={() => setDialog("edit")}>
              <Pencil size={15} />
            </IconButton>
            <IconButton label="Delete endpoint" onClick={() => setDialog("delete")}>
              <Trash2 size={15} />
            </IconButton>
          </div>
        </div>
        <div role="tablist" aria-label="Endpoint" className="mt-2 flex gap-4">
          <button type="button" role="tab" aria-selected={!showLog} className={tab} onClick={() => showLog && setSearch({})}>
            Rules
          </button>
          <button type="button" role="tab" aria-selected={showLog} className={`${tab} flex items-center gap-2`} onClick={() => !showLog && setSearch({ tab: "connections" })}>
            Connections
            {open.length > 0 && (
              <span className="flex items-center gap-1.5 text-xs text-accent">
                <span className="size-1.5 rounded-full bg-accent" /> {open.length} open
              </span>
            )}
          </button>
        </div>
      </header>

      {showLog ? (
        <Connections project={project} endpoint={endpoint} list={connections.data} error={connections.error?.message} url={url} />
      ) : (
        <div className="flex flex-1 flex-col lg:min-h-0 lg:flex-row">
          <section aria-label="Rules" className="shrink-0 border-b border-line p-3 lg:w-72 lg:overflow-y-auto lg:border-r lg:border-b-0">
            <div className="mb-1 flex items-center justify-between pl-2">
              <h2 className="font-medium">Rules</h2>
              <Button variant="ghost" className="px-2" onClick={() => select("new")}>
                <Plus size={14} /> Add
              </Button>
            </div>
            {rules.length > 1 && <p className="mb-2 px-2 text-xs text-faint">Checked top to bottom. The first match is used.</p>}
            {phases.map(
              (phase) =>
                phase.rules.length > 0 && (
                  <div key={phase.heading} className="mb-3">
                    <h3 className="px-2 py-1 text-xs text-faint">{phase.heading}</h3>
                    <ol>
                      {phase.rules.map((r, i) => {
                        const current = r.id === selected?.id;
                        const hidden = !!hiddenBy(r);
                        return (
                          <li key={r.id} className={`relative rounded-lg transition-colors ${current ? "bg-raised" : "hover:bg-panel"}`}>
                            <button type="button" aria-current={current || undefined} onClick={() => select(r.id)} className="w-full rounded-lg px-2 py-2 text-left">
                              <span className={`block truncate ${hidden ? "text-faint" : ""} ${current ? "pr-16" : ""}`}>{r.name || "Untitled"}</span>
                              <span className="block truncate text-xs text-faint">{hidden ? "Never used" : describe(r)}</span>
                            </button>
                            {current && phase.rules.length > 1 && (
                              <span className="absolute top-1.5 right-1 flex">
                                <IconButton label="Move up" className="size-7" disabled={i === 0 || moving} onClick={() => move(phase.rules, i, -1)}>
                                  <ArrowUp size={14} />
                                </IconButton>
                                <IconButton label="Move down" className="size-7" disabled={i === phase.rules.length - 1 || moving} onClick={() => move(phase.rules, i, 1)}>
                                  <ArrowDown size={14} />
                                </IconButton>
                              </span>
                            )}
                          </li>
                        );
                      })}
                    </ol>
                  </div>
                ),
            )}
            {isNew && (
              <p className="rounded-lg border border-dashed border-line-strong px-2 py-2 text-muted" aria-current="true">
                New rule, not saved yet
              </p>
            )}
          </section>

          {selected || isNew ? (
            <RuleEditor
              key={selected?.id ?? "new"}
              endpoint={endpoint}
              saved={selected}
              hiddenBy={selected && hiddenBy(selected)}
              onDirty={setDirty}
              onSaved={async (r) => {
                // Show the saved version at once; the refetch settles the order.
                client.setQueryData<SocketDetail>(["socket", endpoint.id], (e) => e && { ...e, rules: e.rules.map((x) => (x.id === r.id ? r : x)) });
                await refresh();
                if (isNew) select(r.id, true);
              }}
              onDuplicated={async (r) => {
                await refresh();
                select(r.id);
              }}
              onRemoved={async () => {
                await refresh();
                setSearch({}, { replace: true });
              }}
            />
          ) : (
            <div className="flex-1 p-6">
              <h2 className="text-base font-medium">No rules</h2>
              <p className="mt-1 max-w-[48ch] text-muted">Apps can connect, but get no messages until you add a rule or use Send now.</p>
              <Button variant="primary" className="mt-4" onClick={() => select("new")}>
                <Plus size={16} /> Add rule
              </Button>
            </div>
          )}
        </div>
      )}

      {dialog === "send" && <SendDialog endpoint={endpoint} open={open} onClose={() => setDialog(null)} />}
      {dialog === "edit" && <SocketDialog project={project} endpoint={endpoint} onClose={() => setDialog(null)} />}
      {dialog === "delete" && (
        <Confirm
          title="Delete this WebSocket endpoint?"
          description={
            <>
              <span className="font-mono break-all text-ink">WS {endpoint.path}</span> and its {plural(rules.length, "rule")} are removed, and connected apps are disconnected. This can't be undone.
            </>
          }
          action="Delete endpoint"
          onClose={() => setDialog(null)}
          onConfirm={async () => {
            try {
              await sockets.deleteEndpoint(endpoint.id);
              dirty.current = false;
              client.setQueryData<SocketEndpoint[]>(["sockets", project.id], (l) => l?.filter((e) => e.id !== endpoint.id));
              navigate(`/p/${project.id}`);
            } catch (e) {
              toast.error((e as Error).message);
            }
          }}
        />
      )}
      {blocker.state === "blocked" && (
        <Confirm
          title="Discard unsaved changes?"
          description="This rule has changes that aren't live yet."
          action="Discard changes"
          onClose={() => blocker.reset()}
          onConfirm={() => {
            dirty.current = false;
            blocker.proceed();
          }}
        />
      )}
    </div>
  );
}

/** One line for the list: what the rule reacts to. */
function describe(r: Rule) {
  const all = catchesAll(r);
  if (r.on === "refuse") return `Refuse with ${r.status}${all ? "" : `, ${plural(r.conditions.length, "condition")}`}`;
  if (r.on === "connect") return all ? "When connected" : `When connected, ${plural(r.conditions.length, "condition")}`;
  return all ? "Any message" : ruleLabel(r.matchMode, r.conditions.length);
}
