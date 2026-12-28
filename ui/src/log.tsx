import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeft, Check, Plus, X } from "lucide-react";
import { useState } from "react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { toast } from "sonner";
import { api, ApiError, type LogEntry, type LogSummary, type Project } from "./api";
import { CopyButton } from "./endpoint";
import { curlFor, formatJson, generalise, mockUrl, ruleLabel } from "./lib";
import { useShell } from "./shell";
import { Button, Confirm, IconButton } from "./ui";

const failed = (e: LogSummary) => e.outcome !== "matched" && e.outcome !== "cors_preflight";

const RESULT: Record<LogSummary["outcome"], string> = {
  matched: "",
  cors_preflight: "CORS preflight",
  project_not_found: "Unknown project",
  endpoint_not_found: "No endpoint",
  no_response_matched: "No rule matched",
  body_too_large: "Body too large",
  unreadable_body: "Unreadable body",
};

const time = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });

export function LogPage() {
  const { project, endpoints } = useShell();
  return project ? <LogView key={project.id} project={project} sample={endpoints?.[0]} /> : null;
}

function LogView({ project, sample }: { project: Project; sample?: { method: string; path: string } }) {
  const client = useQueryClient();
  const [search, setSearch] = useSearchParams();
  const [onlyFailed, setOnlyFailed] = useState(false);
  const [clearing, setClearing] = useState(false);
  const selected = Number(search.get("e")) || undefined;

  // Pauses by itself while the tab is in the background.
  const log = useQuery({ queryKey: ["log", project.id], queryFn: () => api.log(project.id), refetchInterval: 1500 });
  const entries = log.data ?? [];
  const shown = onlyFailed ? entries.filter(failed) : entries;
  const curl = curlFor(mockUrl(project.name, sample?.path ?? "/hello"), sample?.method ?? "GET");

  return (
    <div className="flex h-full flex-col">
      <header className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-line px-4 py-3 lg:px-6">
        <div className="min-w-0 flex-1 basis-56">
          <h1 className="text-base font-medium tracking-tight">Request log</h1>
          <p className="mt-0.5 text-xs text-faint">
            {log.isError ? <span className="text-danger">{log.error.message}</span> : "Updates live. Keeps the last 300 calls until Mocker restarts."}
          </p>
        </div>
        <fieldset className="flex gap-0.5 rounded-lg bg-panel p-0.5">
          <legend className="sr-only">Show</legend>
          {[false, true].map((v) => (
            <label key={String(v)} className="cursor-pointer rounded-md px-3 py-1 text-muted transition-colors hover:text-ink has-checked:bg-line-strong has-checked:text-ink has-focus-visible:outline-2 has-focus-visible:outline-accent pointer-coarse:py-2.5">
              <input type="radio" name="show" className="sr-only" checked={onlyFailed === v} onChange={() => setOnlyFailed(v)} />
              {v ? "Unanswered" : "All"}
            </label>
          ))}
        </fieldset>
        <Button variant="ghost" disabled={entries.length === 0} onClick={() => setClearing(true)}>
          Clear
        </Button>
      </header>

      {log.data && entries.length === 0 ? (
        <div className="p-6 lg:px-8 lg:py-10">
          <h2 className="text-base font-medium">No requests yet</h2>
          <p className="mt-1 max-w-[52ch] text-muted">Every call to {project.name} shows up here with the rule that answered it, or the reason none did. Try one:</p>
          <div className="mt-4 flex max-w-2xl items-center gap-3 rounded-md border border-line-strong py-1.5 pr-1.5 pl-3">
            <code className="min-w-0 flex-1 font-mono text-[13px] break-all">{curl}</code>
            <CopyButton text={curl}>curl</CopyButton>
          </div>
        </div>
      ) : (
        <div className="flex min-h-0 flex-1">
          <section aria-label="Requests" className={`min-w-0 flex-1 overflow-y-auto p-2 lg:max-w-md lg:border-r lg:border-line ${selected ? "hidden lg:block" : ""}`}>
            <ol>
              {shown.map((e) => (
                <li key={e.id}>
                  <button
                    type="button"
                    aria-current={e.id === selected || undefined}
                    onClick={() => setSearch({ e: String(e.id) }, { replace: true })}
                    className="flex w-full items-baseline gap-2.5 rounded-md px-2 py-1.5 text-left transition-colors hover:bg-panel aria-[current=true]:bg-raised pointer-coarse:py-3"
                  >
                    <span className={`font-mono text-[13px] tabular-nums ${failed(e) ? "text-danger" : "text-ink"}`}>{e.status}</span>
                    <span className="min-w-0 flex-1">
                      <span className="flex gap-2 font-mono text-[13px]">
                        <span className="text-muted">{e.method}</span>
                        <span className="truncate">{(e.projectId ? e.mockPath : e.path) + (e.query && `?${e.query}`)}</span>
                      </span>
                      <span className="block truncate text-xs text-faint">{RESULT[e.outcome] || e.response || "Untitled"}</span>
                    </span>
                    <time dateTime={e.time} className="text-xs text-faint tabular-nums">
                      {time(e.time)}
                    </time>
                  </button>
                </li>
              ))}
            </ol>
            {log.data && shown.length === 0 && <p className="px-2 py-1.5 text-faint">Every request got an answer.</p>}
          </section>
          <section aria-label="Request details" className={`min-w-0 flex-1 overflow-y-auto ${selected ? "" : "hidden lg:block"}`}>
            {selected ? (
              <Detail key={selected} id={selected} project={project} onBack={() => setSearch({}, { replace: true })} />
            ) : (
              <p className="p-6 text-faint">Select a request to see what was sent and how it was matched.</p>
            )}
          </section>
        </div>
      )}

      {clearing && (
        <Confirm
          title="Clear the request log?"
          description="Your mocks stay as they are."
          action="Clear log"
          onClose={() => setClearing(false)}
          onConfirm={async () => {
            try {
              await api.clearLog(project.id);
              setSearch({}, { replace: true });
              await client.invalidateQueries({ queryKey: ["log"] });
              setClearing(false);
            } catch (e) {
              toast.error((e as Error).message);
            }
          }}
        />
      )}
    </div>
  );
}

function Detail({ id, project, onBack }: { id: number; project: Project; onBack: () => void }) {
  // Entries never change, so one fetch is enough.
  const query = useQuery({ queryKey: ["log-entry", id], queryFn: () => api.logEntry(id), staleTime: Infinity });
  const back = (
    <IconButton label="Back to the list" onClick={onBack} className="-ml-2 lg:hidden">
      <ArrowLeft size={16} />
    </IconButton>
  );
  if (query.isError) {
    return (
      <div className="flex items-start gap-2 p-4 lg:p-6">
        {back}
        <p className="py-1.5 text-muted">{(query.error as ApiError).status === 404 ? "This request is no longer in the log." : query.error.message}</p>
      </div>
    );
  }
  if (!query.data) return null;
  const e = query.data;

  return (
    <div className="max-w-3xl space-y-7 px-4 py-4 lg:px-6 lg:py-5">
      <div>
        <div className="flex items-start gap-1">
          {back}
          <h2 className="py-1 font-mono text-base break-all">
            <span className="text-muted">{e.method}</span> <span className="font-medium">{e.path}</span>
            {e.query && <span className="text-muted">?{e.query}</span>}
          </h2>
        </div>
        <Outcome entry={e} project={project} />
      </div>

      {e.checks && e.checks.length > 0 && (
        <div>
          <h3 className="mb-2 font-medium">Rules checked</h3>
          <ol className="space-y-2">
            {e.checks.map((c) => (
              <li key={c.responseId} className="flex gap-2.5">
                {c.matched ? <Check size={15} className="mt-0.5 shrink-0 text-accent" aria-label="Matched" /> : <X size={15} className="mt-0.5 shrink-0 text-faint" aria-label="Not matched" />}
                <span className="min-w-0">
                  <Link to={`/p/${project.id}/e/${e.endpointId}?r=${c.responseId}`} className="underline decoration-line-strong underline-offset-4 hover:decoration-ink">
                    {c.name || "Untitled"}
                  </Link>{" "}
                  <span className="text-faint">{ruleLabel(c.mode, c.conditions)}</span>
                  {c.reason && <span className="block break-words text-muted">{c.reason}</span>}
                </span>
              </li>
            ))}
          </ol>
        </div>
      )}

      <div>
        <h3 className="mb-2 font-medium">Body</h3>
        {e.body ? (
          <pre className="max-h-96 overflow-auto rounded-md border border-line-strong p-3 font-mono text-[13px] leading-relaxed break-words whitespace-pre-wrap">{formatJson(e.body) ?? e.body}</pre>
        ) : (
          <p className="text-faint">{e.binary ? "Binary data, not kept." : "Empty."}</p>
        )}
        {e.truncated && <p className="mt-1.5 text-xs text-faint">Cut off after 64 KB.</p>}
      </div>

      <div>
        <h3 className="mb-2 font-medium">Headers</h3>
        <dl className="grid gap-x-5 gap-y-1 font-mono text-[13px] sm:grid-cols-[minmax(0,auto)_minmax(0,1fr)]">
          {e.headers.map((h, i) => (
            <div key={i} className="contents">
              <dt className="break-words text-muted max-sm:mt-1.5">{h.name}</dt>
              <dd className="break-all">{h.value}</dd>
            </div>
          ))}
        </dl>
      </div>
    </div>
  );
}

/** What happened, and the one thing that would fix it. */
function Outcome({ entry: e, project }: { entry: LogEntry; project: Project }) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const [busy, setBusy] = useState(false);

  const run = async (fn: () => Promise<void>) => {
    setBusy(true);
    try {
      await fn();
    } catch (err) {
      const { message, fields } = err as ApiError;
      toast.error(Object.values(fields ?? {})[0] ?? message);
    } finally {
      setBusy(false);
    }
  };
  const mock = (path?: string) =>
    run(async () => {
      const made = await api.mockFromLog(e.id, path);
      await Promise.all([
        client.invalidateQueries({ queryKey: ["endpoints", project.id] }),
        client.invalidateQueries({ queryKey: ["endpoint", made.endpointId] }),
        client.invalidateQueries({ queryKey: ["projects"] }),
      ]);
      toast.success("Mock created and live. Set what it answers.");
      navigate(`/p/${project.id}/e/${made.endpointId}?r=${made.responseId}`);
    });

  const general = generalise(e.mockPath);
  const blockedPreflight = e.preflight && e.outcome === "endpoint_not_found";

  return (
    <div className="mt-2">
      <p className="text-pretty">
        <span className={`font-mono tabular-nums ${failed(e) ? "text-danger" : ""}`}>{e.status}</span>{" "}
        <span className="text-muted">
          {e.outcome === "matched" && <>Answered by “{e.response || "Untitled"}”.</>}
          {e.outcome === "cors_preflight" && "CORS preflight, answered automatically."}
          {blockedPreflight ? "The browser asked for permission to call this from another origin, and CORS is off." : e.message}
        </span>
      </p>
      <div className="mt-3 flex flex-wrap gap-2">
        {blockedPreflight && !project.cors && (
          <Button
            variant="primary"
            disabled={busy}
            onClick={() =>
              run(async () => {
                await api.updateProject(project.id, { name: project.name, cors: true });
                await client.invalidateQueries({ queryKey: ["projects"] });
                toast.success("CORS is on. Reload your page to try again.");
              })
            }
          >
            Turn on CORS for {project.name}
          </Button>
        )}
        {e.outcome === "endpoint_not_found" && !e.preflight && (
          <>
            <Button variant="primary" disabled={busy} onClick={() => mock(general)} className="max-w-full">
              <Plus size={15} className="shrink-0" /> <span className="truncate">Mock {general}</span>
            </Button>
            {general !== e.mockPath && (
              <Button disabled={busy} onClick={() => mock()} className="max-w-full">
                <span className="truncate">Only {e.mockPath}</span>
              </Button>
            )}
          </>
        )}
        {e.endpointId > 0 && e.matchable && (
          <Button variant={e.outcome === "no_response_matched" ? "primary" : "quiet"} disabled={busy} onClick={() => mock()}>
            <Plus size={15} /> Add response for this request
          </Button>
        )}
      </div>
    </div>
  );
}
