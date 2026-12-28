import { useQuery, useQueryClient } from "@tanstack/react-query";
import type { EditorView } from "@codemirror/view";
import { ArrowDown, ArrowUp, Check, Copy, CopyPlus, Pencil, Plus, Terminal, Trash2, TriangleAlert, X } from "lucide-react";
import { useCallback, useEffect, useRef, useState } from "react";
import { Switch } from "radix-ui";
import { useBlocker, useNavigate, useParams, useSearchParams } from "react-router";
import { toast } from "sonner";
import { api, ApiError, type Endpoint, type EndpointDetail, type Fields, type MockResponse, type Project, type ResponseInput } from "./api";
import { Combobox } from "./combobox";
import { Conditions } from "./conditions";
import { EndpointDialog } from "./dialogs";
import { catchesAll, CONTENT_TYPE_GROUPS, curlFor, formatJson, LANGUAGES, languageOf, mockUrl, MOD, plural, ruleLabel, RULES, ruleOf, STATUS, STATUS_GROUPS } from "./lib";
import { PlaceholderMenu } from "./placeholders";
import { Missing, useShell } from "./shell";
import { Button, CodeEditor, Confirm, Dialog, Field, IconButton, Kbd, Message } from "./ui";

const BLANK: ResponseInput = {
  name: "",
  conditions: [],
  matchMode: "contains",
  matchBody: '{\n  "field": "value"\n}',
  status: 200,
  contentType: "application/json",
  headers: [],
  body: "{}",
  template: true,
  delayMs: 0,
};

// GET and HEAD rarely carry a body, so start from a query condition instead.
const blankFor = (method: string): ResponseInput =>
  method === "GET" || method === "HEAD"
    ? { ...BLANK, matchMode: "any", conditions: [{ source: "query", name: "", op: "equals", value: "" }] }
    : BLANK;

const strip = ({ name, conditions, matchMode, matchBody, status, contentType, headers, body, template, delayMs }: ResponseInput): ResponseInput => ({
  name, conditions, matchMode, matchBody, status, contentType, headers, body, template, delayMs,
});
const same = (a: ResponseInput, b: ResponseInput) => JSON.stringify(strip(a)) === JSON.stringify(strip(b));

export function EndpointPage() {
  const { project } = useShell();
  const id = Number(useParams().eid);
  const query = useQuery({ queryKey: ["endpoint", id], queryFn: () => api.endpoint(id) });

  if (query.isError && (query.error as ApiError).status === 404) return <Missing />;
  if (query.isError && !query.data) return <p className="p-6 text-danger">{query.error.message}</p>;
  if (!query.data || !project) return null;
  if (query.data.projectId !== project.id) return <Missing />;
  return <EndpointView key={id} project={project} endpoint={query.data} />;
}

function EndpointView({ project, endpoint }: { project: Project; endpoint: EndpointDetail }) {
  const client = useQueryClient();
  const navigate = useNavigate();
  const [search, setSearch] = useSearchParams();
  const [editing, setEditing] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [moving, setMoving] = useState(false);

  const { responses } = endpoint;
  const isNew = search.get("r") === "new";
  const catchAll = responses.findIndex(catchesAll);
  // Open on the usual answer, not on whichever special case comes first.
  const selected = isNew ? undefined : (responses.find((r) => r.id === Number(search.get("r"))) ?? responses[catchAll] ?? responses[0]);
  const unreachable = (i: number) => catchAll !== -1 && i > catchAll;

  // Blocks navigation while the open editor has changes. A ref, so that saving
  // can clear it and navigate within the same tick.
  const dirty = useRef(false);
  const setDirty = useCallback((d: boolean) => void (dirty.current = d), []);
  const blocker = useBlocker(({ currentLocation: a, nextLocation: b }) => dirty.current && a.pathname + a.search !== b.pathname + b.search);
  useEffect(() => {
    const warn = (e: BeforeUnloadEvent) => dirty.current && e.preventDefault();
    window.addEventListener("beforeunload", warn);
    return () => window.removeEventListener("beforeunload", warn);
  }, []);

  const refresh = () => client.invalidateQueries({ queryKey: ["endpoint", endpoint.id] });
  const select = (r: number | "new", replace = false) => setSearch({ r: String(r) }, { replace });

  const move = async (index: number, by: number) => {
    const ids = responses.map((r) => r.id);
    [ids[index], ids[index + by]] = [ids[index + by], ids[index]];
    setMoving(true);
    try {
      await api.reorder(endpoint.id, ids);
    } catch (e) {
      toast.error((e as Error).message);
    }
    await refresh();
    setMoving(false);
  };

  const url = mockUrl(project.name, endpoint.path);

  return (
    <div className="flex h-full flex-col overflow-y-auto lg:overflow-hidden">
      <header className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-line px-4 py-3 lg:px-6">
        <div className="min-w-0 flex-1 basis-64">
          <h1 className="flex items-baseline gap-2.5 font-mono text-base">
            <span className="text-muted">{endpoint.method}</span>
            <span className="min-w-0 font-medium break-all">{endpoint.path}</span>
          </h1>
          <p className="mt-0.5 truncate font-mono text-xs text-faint" title={url}>
            {url}
          </p>
        </div>
        <div className="flex items-center gap-1">
          <CopyButton text={url}>
            URL
          </CopyButton>
          <CopyButton text={curlFor(url, endpoint.method, selected)} icon={<Terminal size={14} />}>
            curl
          </CopyButton>
          <IconButton label="Edit method and path" onClick={() => setEditing(true)}>
            <Pencil size={15} />
          </IconButton>
          <IconButton label="Delete endpoint" onClick={() => setDeleting(true)}>
            <Trash2 size={15} />
          </IconButton>
        </div>
      </header>

      <div className="flex flex-1 flex-col lg:min-h-0 lg:flex-row">
        <section aria-label="Responses" className="shrink-0 border-b border-line p-3 lg:w-72 lg:overflow-y-auto lg:border-r lg:border-b-0">
          <div className="mb-1 flex items-center justify-between pl-2">
            <h2 className="font-medium">Responses</h2>
            <Button variant="ghost" className="px-2" onClick={() => select("new")}>
              <Plus size={14} /> Add
            </Button>
          </div>
          {responses.length > 1 && <p className="mb-2 px-2 text-xs text-faint">Checked top to bottom. The first match answers.</p>}
          <ol>
            {responses.map((r, i) => {
              const current = r.id === selected?.id;
              return (
                <li key={r.id} className={`group relative rounded-lg transition-colors ${current ? "bg-raised" : "hover:bg-panel"}`}>
                  <button type="button" aria-current={current || undefined} onClick={() => select(r.id)} className="flex w-full items-baseline gap-2.5 rounded-lg px-2 py-2 text-left">
                    <span className={`font-mono text-[13px] tabular-nums ${unreachable(i) ? "text-faint" : "text-ink"}`}>{r.status}</span>
                    <span className="min-w-0 flex-1">
                      <span className={`block truncate ${unreachable(i) ? "text-faint" : ""} ${current ? "pr-16" : ""}`}>{r.name || "Untitled"}</span>
                      <span className="block truncate text-xs text-faint">{unreachable(i) ? "Never reached" : ruleLabel(r.matchMode, r.conditions.length)}</span>
                    </span>
                  </button>
                  {current && responses.length > 1 && (
                    <span className="absolute top-1.5 right-1 flex">
                      <IconButton label="Move up" className="size-7" disabled={i === 0 || moving} onClick={() => move(i, -1)}>
                        <ArrowUp size={14} />
                      </IconButton>
                      <IconButton label="Move down" className="size-7" disabled={i === responses.length - 1 || moving} onClick={() => move(i, 1)}>
                        <ArrowDown size={14} />
                      </IconButton>
                    </span>
                  )}
                </li>
              );
            })}
            {isNew && (
              <li className="rounded-lg border border-dashed border-line-strong px-2 py-2 text-muted" aria-current="true">
                New response, not saved yet
              </li>
            )}
          </ol>
        </section>

        {selected || isNew ? (
          <Editor
            key={selected?.id ?? "new"}
            endpoint={endpoint}
            saved={selected}
            hiddenBy={selected && unreachable(responses.indexOf(selected)) ? responses[catchAll] : undefined}
            onDirty={setDirty}
            onSaved={async (r) => {
              // Show the saved version at once; the refetch settles the order.
              client.setQueryData<EndpointDetail>(["endpoint", endpoint.id], (e) =>
                e && { ...e, responses: e.responses.map((x) => (x.id === r.id ? r : x)) },
              );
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
            <h2 className="text-base font-medium">No responses</h2>
            <p className="mt-1 max-w-[48ch] text-muted">Until you add one, this endpoint answers every request with a 404 that says nothing matched.</p>
            <Button variant="primary" className="mt-4" onClick={() => select("new")}>
              <Plus size={16} /> Add response
            </Button>
          </div>
        )}
      </div>

      {editing && <EndpointDialog project={project} endpoint={endpoint} onClose={() => setEditing(false)} />}
      {deleting && (
        <Confirm
          title="Delete this endpoint?"
          description={
            <>
              <span className="font-mono break-all text-ink">
                {endpoint.method} {endpoint.path}
              </span>{" "}
              {responses.length > 0 ? `and its ${plural(responses.length, "response")} stop` : "stops"} answering right away. This can't be undone.
            </>
          }
          action="Delete endpoint"
          onClose={() => setDeleting(false)}
          onConfirm={async () => {
            try {
              await api.deleteEndpoint(endpoint.id);
              dirty.current = false;
              client.setQueryData<Endpoint[]>(["endpoints", project.id], (l) => l?.filter((e) => e.id !== endpoint.id));
              navigate(`/p/${project.id}`);
              await client.invalidateQueries({ queryKey: ["projects"] });
            } catch (e) {
              toast.error((e as Error).message);
            }
          }}
        />
      )}
      {blocker.state === "blocked" && (
        <Confirm
          title="Discard unsaved changes?"
          description="This response has changes that aren't live yet."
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

export function CopyButton({ text, icon = <Copy size={14} />, children }: { text: string; icon?: React.ReactNode; children: string }) {
  const [copied, setCopied] = useState(false);
  useEffect(() => {
    if (!copied) return;
    const t = setTimeout(() => setCopied(false), 1500);
    return () => clearTimeout(t);
  }, [copied]);
  return (
    <Button
      aria-label={copied ? "Copied" : `Copy ${children}`}
      onClick={async () => {
        try {
          await navigator.clipboard.writeText(text);
          setCopied(true);
        } catch {
          // The clipboard API needs HTTPS or localhost.
          toast.error("The browser blocked copying. Copy this instead:", { description: text, duration: 15000 });
        }
      }}
    >
      {copied ? <Check size={14} className="text-accent" /> : icon}
      {children}
    </Button>
  );
}

function Editor({ endpoint, saved, hiddenBy, onDirty, onSaved, onDuplicated, onRemoved }: {
  endpoint: EndpointDetail;
  saved?: MockResponse;
  hiddenBy?: MockResponse;
  onDirty: (d: boolean) => void;
  onSaved: (r: MockResponse) => Promise<void>;
  onDuplicated: (r: MockResponse) => Promise<void>;
  onRemoved: () => Promise<void>;
}) {
  const base: ResponseInput = saved ?? blankFor(endpoint.method);
  // Null while untouched, so edits made elsewhere still show up.
  const [draft, setDraft] = useState<ResponseInput | null>(null);
  const startedFrom = useRef<string | undefined>(undefined);
  const [clash, setClash] = useState(false);
  const [errors, setErrors] = useState<Fields>({});
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState(false);
  const value = draft ?? base;
  const dirty = draft !== null && !same(draft, base);
  const canSave = (dirty || !saved) && !busy;

  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty, onDirty]);

  const set = (patch: Partial<ResponseInput>) => {
    if (draft === null) startedFrom.current = saved?.rev;
    setDraft((d) => ({ ...strip(d ?? base), ...patch }));
    setErrors((e) => Object.fromEntries(Object.entries(e).filter(([k]) => !(k in patch))));
  };

  const save = async (overwrite = false) => {
    if (!canSave) return;
    setBusy(true);
    setErrors({});
    const sent = strip(value);
    try {
      const r = saved ? await api.updateResponse(saved.id, sent, overwrite ? undefined : startedFrom.current) : await api.createResponse(endpoint.id, sent);
      setClash(false);
      startedFrom.current = r.rev;
      // Keep anything typed while the request was in flight.
      setDraft((d) => (d === null || same(d, sent) ? null : d));
      onDirty(false);
      await onSaved(r);
      toast.success("Saved and live");
    } catch (e) {
      const err = e as ApiError;
      if (err.status === 409) setClash(true);
      else if (err.fields && Object.keys(err.fields).length) setErrors(err.fields);
      else toast.error(err.message);
    } finally {
      setBusy(false);
    }
  };

  const client = useQueryClient();
  const bodyEditor = useRef<EditorView | null>(null);
  const saveRef = useRef(save);
  saveRef.current = save;
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "s") {
        e.preventDefault();
        // Not while a dialog is asking something.
        if (!document.querySelector('[role="dialog"]')) saveRef.current();
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  const rule = ruleOf(value.matchMode);
  const language = languageOf(value.contentType);
  const isJson = language === "json";
  const bodyless = value.status === 204 || value.status === 304;
  const act = (fn: () => Promise<void>) => fn().catch((e: Error) => void toast.error(e.message));

  return (
    <section aria-label="Response editor" className="flex min-w-0 flex-1 flex-col lg:overflow-y-auto">
      {clash && (
        <Dialog
          title="Someone else changed this response"
          description="They saved it while you were editing. Your changes are still here and not live yet."
          onClose={() => setClash(false)}
        >
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={() => setClash(false)}>
              Keep editing
            </Button>
            <Button
              onClick={async () => {
                setClash(false);
                setDraft(null);
                await client.invalidateQueries({ queryKey: ["endpoint", endpoint.id] });
              }}
            >
              Load theirs
            </Button>
            <Button variant="danger" disabled={busy} onClick={() => save(true)}>
              Replace with mine
            </Button>
          </div>
        </Dialog>
      )}
      <div className="sticky top-0 z-10 flex flex-wrap items-center gap-2 border-b border-line bg-canvas px-4 py-2.5 lg:px-6">
        <input
          aria-label="Response name"
          aria-invalid={!!errors.name}
          value={value.name}
          onChange={(e) => set({ name: e.target.value })}
          placeholder={saved ? "Untitled" : "Name this response"}
          autoComplete="off"
          className="field -ml-3 min-w-0 flex-1 basis-40 border-transparent bg-transparent text-base font-medium tracking-tight"
        />
        {saved && !dirty && (
          <>
            <IconButton label="Duplicate response" onClick={() => act(async () => onDuplicated(await api.duplicateResponse(saved.id)))}>
              <CopyPlus size={15} />
            </IconButton>
            <IconButton label="Delete response" onClick={() => setRemoving(true)}>
              <Trash2 size={15} />
            </IconButton>
          </>
        )}
        {(dirty || !saved) && (
          <Button
            variant="ghost"
            onClick={() => {
              setDraft(null);
              setErrors({});
              onDirty(false);
              if (!saved) act(onRemoved);
            }}
          >
            Discard
          </Button>
        )}
        <Button variant="primary" disabled={!canSave} onClick={() => save()}>
          Save <span className="text-xs opacity-65 pointer-coarse:hidden">{MOD}S</span>
        </Button>
        <span role="status" className="sr-only">
          {dirty ? "Unsaved changes" : ""}
        </span>
        {errors.name && <Message error={errors.name} />}
      </div>

      <div className="w-full max-w-3xl space-y-9 px-4 py-6 lg:px-6">
        {hiddenBy && (
          <p className="flex gap-2.5 rounded-md bg-raised px-3 py-2.5 text-pretty">
            <TriangleAlert size={16} className="mt-0.5 shrink-0 text-muted" />
            <span>
              This response is never sent. “{hiddenBy.name || "Untitled"}” above it matches any request. Move this one up to use it.
            </span>
          </p>
        )}

        <div>
          <h3 className="mb-3 text-base font-medium tracking-tight">When the request matches</h3>
          <Conditions value={value.conditions} onChange={(conditions) => set({ conditions })} path={endpoint.path} error={errors.conditions} />
          <fieldset className="mt-5">
            <legend className="mb-1.5 text-muted">Whole body</legend>
            <div className="inline-flex flex-wrap gap-0.5 rounded-lg bg-panel p-0.5">
              {RULES.map((r) => (
                <label
                  key={r.mode}
                  className="cursor-pointer rounded-md px-3 py-1.5 text-muted transition-colors hover:text-ink has-checked:bg-line-strong has-checked:text-ink has-focus-visible:outline-2 has-focus-visible:outline-accent pointer-coarse:py-3"
                >
                  <input type="radio" name="rule" className="sr-only" checked={value.matchMode === r.mode} onChange={() => set({ matchMode: r.mode })} />
                  {r.label}
                </label>
              ))}
            </div>
            <Message
              error={errors.matchMode}
              hint={
                value.matchMode !== "any" && (endpoint.method === "GET" || endpoint.method === "HEAD")
                  ? `${rule.help} ${endpoint.method} requests rarely send a body, so this may never match. Use a query or header condition instead.`
                  : rule.help
              }
            />
          </fieldset>
          {value.matchMode !== "any" && (
            <div className="mt-4">
              <EditorHeader label={value.matchMode === "schema" ? "Schema" : "Expected body"} text={value.matchBody} onFormat={(matchBody) => set({ matchBody })} />
              <CodeEditor
                label={value.matchMode === "schema" ? "JSON Schema" : "Request body to match"}
                value={value.matchBody}
                onChange={(matchBody) => set({ matchBody })}
                language={value.matchMode !== "exact" || /^\s*[[{"]/.test(value.matchBody) ? "json" : "text"}
                invalid={!!errors.matchBody}
              />
              <Message error={errors.matchBody} />
            </div>
          )}
        </div>

        <div>
          <h3 className="mb-3 text-base font-medium tracking-tight">Respond with</h3>
          <div className="grid gap-4 sm:grid-cols-[9rem_minmax(0,1fr)_9rem]">
            <Field id="status" label="Status" error={errors.status} hint={STATUS[value.status]}>
              <Combobox
                id="status"
                value={String(value.status)}
                onChange={(v) => set({ status: Number(v) })}
                groups={STATUS_GROUPS}
                placeholder="Search code or name"
                custom={(v) => /^[2-5]\d\d$/.test(v)}
                invalid={!!errors.status}
              />
            </Field>
            <Field id="content-type" label="Content type" error={errors.contentType}>
              <Combobox
                id="content-type"
                value={value.contentType}
                // An untouched JSON starter makes no sense in another format.
                onChange={(contentType) => set({ contentType, ...(value.body.trim() === "{}" && languageOf(contentType) !== "json" ? { body: "" } : {}) })}
                groups={CONTENT_TYPE_GROUPS}
                placeholder="Search or type your own"
                custom={(v) => /^[^\s/]+\/\S.*$/.test(v)}
                invalid={!!errors.contentType}
              />
            </Field>
            <Field id="delay" label="Delay (ms)" error={errors.delayMs}>
              <NumberInput id="delay" value={value.delayMs} onChange={(delayMs) => set({ delayMs })} invalid={!!errors.delayMs} />
            </Field>
          </div>

          <div className="mt-5">
            <EditorHeader label="Body" note={LANGUAGES[language]} text={value.body} onFormat={isJson ? (body) => set({ body }) : undefined} template={value.template}>
              {value.template && <PlaceholderMenu path={endpoint.path} conditions={value.conditions} editor={bodyEditor} />}
            </EditorHeader>
            <CodeEditor label="Response body" value={value.body} onChange={(body) => set({ body })} language={language} invalid={!!errors.body} minHeight="200px" template={value.template} editor={bodyEditor} />
            <Message error={errors.body} hint={bodyless && value.body.trim() ? `${value.status} responses can't carry a body, so this won't be sent.` : undefined} />
          </div>

          <label className="mt-4 flex cursor-pointer items-start gap-3">
            <Switch.Root
              checked={value.template}
              onCheckedChange={(template) => set({ template, body: value.body })}
              aria-describedby="template-help"
              className="mt-0.5 h-5 w-9 shrink-0 rounded-full bg-line-strong p-0.5 transition-colors data-[state=checked]:bg-accent"
            >
              <Switch.Thumb className="block size-4 rounded-full bg-ink transition-transform data-[state=checked]:translate-x-4 data-[state=checked]:bg-accent-ink" />
            </Switch.Root>
            <span>
              Fill in placeholders
              <span id="template-help" className="mt-0.5 block text-xs text-pretty text-faint">
                Replaces values like <span className="font-mono">{"{{uuid}}"}</span> in the body and headers. Turn it off to send double braces as written.
              </span>
            </span>
          </label>

          <div className="mt-5">
            <div className="mb-1.5 flex items-center justify-between">
              <h4 className="text-muted">Headers</h4>
              <Button variant="ghost" className="-mr-2 px-2" onClick={() => set({ headers: [...value.headers, { name: "", value: "" }] })}>
                <Plus size={14} /> Add header
              </Button>
            </div>
            <div className="space-y-2">
              {value.headers.map((h, i) => {
                const edit = (patch: Partial<typeof h>) => set({ headers: value.headers.map((x, j) => (j === i ? { ...x, ...patch } : x)) });
                return (
                  <div key={i} className="flex gap-2">
                    <input aria-label={`Header ${i + 1} name`} placeholder="X-Request-Id" value={h.name} onChange={(e) => edit({ name: e.target.value })} className="field basis-2/5 font-mono text-[13px]" spellCheck={false} />
                    <input aria-label={`Header ${i + 1} value`} placeholder="Value" value={h.value} onChange={(e) => edit({ value: e.target.value })} className="field flex-1 font-mono text-[13px]" spellCheck={false} />
                    <IconButton label={`Remove header ${i + 1}`} onClick={() => set({ headers: value.headers.filter((_, j) => j !== i) })}>
                      <X size={15} />
                    </IconButton>
                  </div>
                );
              })}
            </div>
            <Message error={errors.headers} hint={value.headers.length === 0 ? "None beyond the content type." : undefined} />
          </div>
        </div>
        <p className="text-xs text-faint pointer-coarse:hidden">
          <Kbd>{MOD}S</Kbd> saves and puts the change live.
        </p>
      </div>

      {removing && saved && (
        <Confirm
          title={`Delete “${saved.name || "Untitled"}”?`}
          description="Requests it matched fall through to the next response. This can't be undone."
          action="Delete response"
          onClose={() => setRemoving(false)}
          onConfirm={() =>
            act(async () => {
              await api.deleteResponse(saved.id);
              await onRemoved();
            })
          }
        />
      )}
    </section>
  );
}

function EditorHeader({ label, note, text, onFormat, template, children }: { label: string; note?: string; text: string; onFormat?: (t: string) => void; template?: boolean; children?: React.ReactNode }) {
  return (
    <div className="mb-1.5 flex h-7 items-center justify-between">
      <h4 className="mr-auto text-muted">
        {label}
        {note && <span className="ml-2 text-xs text-faint">{note}</span>}
      </h4>
      {children}
      {onFormat && (
        <Button
          variant="ghost"
          className="-mr-2 h-7 px-2"
          onClick={() => {
            const out = formatJson(text, template);
            if (out === null) toast.error("Can't format this: it isn't valid JSON yet.");
            else onFormat(out);
          }}
        >
          Format
        </Button>
      )}
    </div>
  );
}

/** Digits only; an emptied box counts as 0. */
function NumberInput({ id, value, onChange, invalid }: { id: string; value: number; onChange: (n: number) => void; invalid: boolean }) {
  return (
    <input
      id={id}
      inputMode="numeric"
      className="field font-mono text-[13px] tabular-nums"
      value={String(value)}
      onChange={(e) => onChange(Number(e.target.value.replace(/\D/g, "").slice(0, 6)))}
      aria-invalid={invalid}
      aria-describedby={`${id}-msg`}
    />
  );
}
