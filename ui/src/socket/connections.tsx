import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowDownLeft, ArrowLeft, ArrowUpRight, Plus } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { toast } from "sonner";
import { api, type ApiError, type Project } from "../api";
import { CopyButton } from "../endpoint";
import { plural } from "../lib";
import { Button, IconButton } from "../ui";
import { sockets, type Connection, type ConnectionDetail, type Line, type SocketEndpoint } from "./api";
import { clock, SendLine } from "./send";

const failed = (c: Connection) => c.outcome !== "connected" && c.outcome !== "refused";

function state(c: Connection) {
  if (c.outcome === "refused") return `Refused with ${c.status}`;
  if (c.outcome === "origin_refused") return "Refused: another origin";
  if (c.outcome !== "connected") return "Failed to connect";
  return c.open ? "Open" : "Closed";
}

function ending(c: Connection) {
  const who = c.closedBy === "app" ? "The app closed it" : c.closedBy === "mocker" ? "Mocker closed it" : "The connection broke off";
  return `${who}${c.closeCode > 0 ? ` with ${c.closeCode}` : ""}${c.closeReason ? `: ${c.closeReason}` : ""}.`;
}

export function Connections({ project, endpoint, list, error, url }: { project: Project; endpoint: SocketEndpoint; list?: Connection[]; error?: string; url: string }) {
  const client = useQueryClient();
  const [search, setSearch] = useSearchParams();
  const selected = Number(search.get("c")) || undefined;
  const pick = (id?: number) => setSearch(id ? { tab: "connections", c: String(id) } : { tab: "connections" }, { replace: true });
  const code = `new WebSocket("${url.replace(/\{[^/}]+\}/g, "1")}")`;

  if (error && !list) return <p className="p-6 text-danger">{error}</p>;
  if (!list) return null;
  if (list.length === 0) {
    return (
      <div className="p-6 lg:px-8 lg:py-10">
        <h2 className="text-base font-medium">No connections yet</h2>
        <p className="mt-1 max-w-[52ch] text-muted">When an app connects, both sides of the conversation show up here. Point yours at this endpoint:</p>
        <div className="mt-4 flex max-w-2xl items-center gap-3 rounded-md border border-line-strong py-1.5 pr-1.5 pl-3">
          <code className="min-w-0 flex-1 font-mono text-[13px] break-all">{code}</code>
          <CopyButton text={code}>code</CopyButton>
        </div>
      </div>
    );
  }
  return (
    <div className="flex min-h-0 flex-1">
      <section aria-label="Connections" className={`min-w-0 flex-1 overflow-y-auto p-2 lg:max-w-xs lg:border-r lg:border-line ${selected ? "hidden lg:block" : ""}`}>
        <div className="flex items-center justify-between pl-2 text-xs text-faint">
          Kept until Mocker restarts
          <Button
            variant="ghost"
            className="px-2"
            disabled={list.every((c) => c.open)}
            onClick={async () => {
              try {
                await sockets.clearConnections(endpoint.id);
                await client.invalidateQueries({ queryKey: ["socket-connections", endpoint.id] });
              } catch (e) {
                toast.error((e as Error).message);
              }
            }}
          >
            Clear closed
          </Button>
        </div>
        <ol>
          {list.map((c) => (
            <li key={c.id}>
              <button
                type="button"
                aria-current={c.id === selected || undefined}
                onClick={() => pick(c.id)}
                className="flex w-full items-baseline gap-2.5 rounded-md px-2 py-1.5 text-left transition-colors hover:bg-panel aria-[current=true]:bg-raised pointer-coarse:py-3"
              >
                <span className={`size-1.5 shrink-0 self-center rounded-full ${c.open ? "bg-accent" : failed(c) ? "bg-danger" : "bg-line-strong"}`} />
                <span className="min-w-0 flex-1">
                  <span className="block truncate font-mono text-[13px]">{c.path + (c.query && `?${c.query}`)}</span>
                  <span className="block truncate text-xs text-faint">
                    {state(c)}
                    {c.messages > 0 && `, ${plural(c.messages, "message")}`}
                    {c.unanswered > 0 && <span className="text-danger">, {c.unanswered} unanswered</span>}
                  </span>
                </span>
                <time dateTime={c.time} className="text-xs text-faint tabular-nums">
                  {clock(c.time)}
                </time>
              </button>
            </li>
          ))}
        </ol>
      </section>
      <section aria-label="Connection details" className={`min-w-0 flex-1 ${selected ? "" : "hidden lg:block"}`}>
        {selected ? <Detail key={selected} id={selected} project={project} onBack={() => pick()} /> : <p className="p-6 text-faint">Select a connection to read the conversation.</p>}
      </section>
    </div>
  );
}

function Detail({ id, project, onBack }: { id: number; project: Project; onBack: () => void }) {
  const query = useQuery({
    queryKey: ["socket-connection", id],
    queryFn: () => sockets.connection(id),
    refetchInterval: (q) => (q.state.data && !q.state.data.open ? false : 1000),
  });
  const c = query.data;
  const scroller = useRef<HTMLDivElement>(null);
  const atEnd = useRef(true);
  const last = c?.lines.at(-1)?.id;
  // Follows the conversation, unless someone scrolled up to read.
  useEffect(() => {
    if (atEnd.current) scroller.current?.scrollTo({ top: scroller.current.scrollHeight });
  }, [last]);

  const back = (
    <IconButton label="Back to the list" onClick={onBack} className="-ml-2 lg:hidden">
      <ArrowLeft size={16} />
    </IconButton>
  );
  if (!c) {
    return (
      <div className="flex items-start gap-2 p-4 lg:p-6">
        {back}
        {query.isError && <p className="py-1.5 text-muted">{(query.error as ApiError).status === 404 ? "This connection is no longer in the log." : query.error.message}</p>}
      </div>
    );
  }
  const dropped = c.messages - c.lines.length;
  return (
    <div className="flex h-full flex-col">
      <div
        ref={scroller}
        onScroll={(e) => {
          const el = e.currentTarget;
          atEnd.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
        }}
        className="min-h-0 flex-1 overflow-y-auto px-4 py-4 lg:px-6"
      >
        <div className="flex items-start gap-1">
          {back}
          <h2 className="py-1 font-mono text-base break-all">
            <span className="font-medium">{c.path}</span>
            {c.query && <span className="text-muted">?{c.query}</span>}
          </h2>
        </div>
        <p className="text-muted">
          <span className={c.open ? "text-accent" : failed(c) ? "text-danger" : ""}>{state(c)}</span> {c.message || (c.open ? `since ${clock(c.time)}` : `at ${clock(c.ended ?? c.time)}. ${ending(c)}`)}
        </p>
        {c.outcome === "origin_refused" && !project.cors && <AllowOrigins project={project} />}

        <details className="mt-3">
          <summary className="cursor-pointer text-muted hover:text-ink">Handshake</summary>
          {c.checks.length > 0 && (
            <ul className="mt-2 space-y-1 text-muted">
              {c.checks.map((k) => (
                <li key={k.ruleId}>
                  {k.name || "Untitled"}: {k.matched ? "matched" : k.reason}
                </li>
              ))}
            </ul>
          )}
          <dl className="mt-2 grid gap-x-5 gap-y-1 font-mono text-[13px] sm:grid-cols-[minmax(0,auto)_minmax(0,1fr)]">
            {c.headers.map((h, i) => (
              <div key={i} className="contents">
                <dt className="break-words text-muted max-sm:mt-1.5">{h.name}</dt>
                <dd className="break-all">{h.value}</dd>
              </div>
            ))}
          </dl>
        </details>

        {c.outcome === "connected" && (
          <>
            {dropped > 0 && <p className="mt-4 text-xs text-faint">{plural(dropped, "older message")} not kept.</p>}
            {c.lines.length === 0 && <p className="mt-4 text-faint">No messages yet.</p>}
            <ol className="mt-4 space-y-3">
              {c.lines.map((l) => (
                <LineView key={l.id} line={l} connection={c} project={project} />
              ))}
            </ol>
          </>
        )}
      </div>
      {c.open && <SendLine endpointId={c.endpointId} connection={c.id} />}
    </div>
  );
}

function LineView({ line: l, connection: c, project }: { line: Line; connection: ConnectionDetail; project: Project }) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const [busy, setBusy] = useState(false);
  const unanswered = l.incoming && !l.ruleId;
  return (
    <li className="flex items-start gap-2.5">
      {l.incoming ? <ArrowUpRight size={15} className="mt-0.5 shrink-0 text-muted" aria-label="From the app" /> : <ArrowDownLeft size={15} className="mt-0.5 shrink-0 text-accent" aria-label="From Mocker" />}
      <div className="min-w-0 flex-1">
        <pre className="max-h-64 overflow-auto font-mono text-[13px] break-words whitespace-pre-wrap">{l.binary ? <span className="text-faint">Binary data, not kept.</span> : l.body || <span className="text-faint">Empty.</span>}</pre>
        {l.truncated && <p className="text-xs text-faint">Cut off after 64 KB.</p>}
        <p className="text-xs text-faint">
          {l.byHand && "Sent by hand"}
          {l.ruleId > 0 && (
            <>
              {l.incoming ? "Matched " : ""}
              <Link to={`/p/${project.id}/ws/${c.endpointId}?r=${l.ruleId}`} className="underline decoration-line-strong underline-offset-4 hover:decoration-ink">
                {l.rule || "Untitled"}
              </Link>
            </>
          )}
          {unanswered && <span className="text-danger">No rule matched</span>}
        </p>
        {unanswered && (
          <>
            <ul className="mt-1 text-xs text-muted">
              {l.checks.map((k) => (
                <li key={k.ruleId} className="break-words">
                  {k.name || "Untitled"}: {k.reason}
                </li>
              ))}
            </ul>
            {!l.binary && !l.truncated && (
              <Button
                className="mt-2"
                disabled={busy}
                onClick={async () => {
                  setBusy(true);
                  try {
                    const rule = await sockets.reply(c.id, l.id);
                    await client.invalidateQueries({ queryKey: ["socket", c.endpointId] });
                    toast.success("Rule created and live. Set what it answers.");
                    navigate(`/p/${project.id}/ws/${c.endpointId}?r=${rule.id}`);
                  } catch (e) {
                    toast.error((e as Error).message);
                    setBusy(false);
                  }
                }}
              >
                <Plus size={14} /> Add reply for this message
              </Button>
            )}
          </>
        )}
      </div>
      <time dateTime={l.time} className="mt-0.5 text-xs text-faint tabular-nums">
        {clock(l.time)}
      </time>
    </li>
  );
}

function AllowOrigins({ project }: { project: Project }) {
  const client = useQueryClient();
  const [busy, setBusy] = useState(false);
  return (
    <Button
      variant="primary"
      className="mt-3"
      disabled={busy}
      onClick={async () => {
        setBusy(true);
        try {
          await api.updateProject(project.id, { name: project.name, cors: true });
          await client.invalidateQueries({ queryKey: ["projects"] });
          toast.success("Browser calls are allowed. Reload your page to try again.");
        } catch (e) {
          toast.error((e as Error).message);
        }
        setBusy(false);
      }}
    >
      Turn on CORS for {project.name}
    </Button>
  );
}
