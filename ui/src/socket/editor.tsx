import { useQueryClient } from "@tanstack/react-query";
import { ArrowDown, ArrowUp, CopyPlus, Plus, Trash2, TriangleAlert, X } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import type { ApiError, Fields } from "../api";
import { Conditions } from "../conditions";
import { MOD, RULES, ruleOf, STATUS } from "../lib";
import { Button, CodeEditor, Confirm, Dialog, Field, IconButton, Kbd, Message } from "../ui";
import { sockets, type Message as Outgoing, type Rule, type RuleInput, type SocketEndpoint, type Trigger } from "./api";
import { BodyEditor, Choice, FORMATS, NumberInput, Toggle } from "./parts";

const BLANK: RuleInput = {
  name: "",
  on: "message",
  conditions: [{ source: "body", name: "type", op: "equals", value: "" }],
  matchMode: "any",
  matchBody: "",
  format: "json",
  template: true,
  messages: [{ body: "{}", delayMs: 0 }],
  repeatMs: 0,
  closeCode: 0,
  closeReason: "",
  status: 401,
  body: "",
};

/** What is sent to the server: without what belongs to another trigger. */
function clean({ name, on, conditions, matchMode, matchBody, format, template, messages, repeatMs, closeCode, closeReason, status, body }: RuleInput): RuleInput {
  const r = { name, on, conditions, matchMode, matchBody, format, template, messages, repeatMs, closeCode, closeReason, status, body };
  if (on !== "message") Object.assign(r, { matchMode: "any", matchBody: "" });
  if (on === "refuse") return { ...r, messages: [], repeatMs: 0, closeCode: 0, closeReason: "" };
  return { ...r, body: "" };
}
const same = (a: RuleInput, b: RuleInput) => JSON.stringify(clean(a)) === JSON.stringify(clean(b));

const TRIGGERS: [Trigger, string][] = [
  ["message", "A message arrives"],
  ["connect", "An app connects"],
  ["refuse", "Refuse to connect"],
];
const HELP: Record<Trigger, string> = {
  message: "Checked for every message the app sends.",
  connect: "Checked once, and sent as soon as the connection is open.",
  refuse: "Checked once. The app gets an HTTP error instead of a connection.",
};

type Then = "stay" | "repeat" | "close";

export function RuleEditor({ endpoint, saved, hiddenBy, onDirty, onSaved, onDuplicated, onRemoved }: {
  endpoint: SocketEndpoint;
  saved?: Rule;
  hiddenBy?: Rule;
  onDirty: (d: boolean) => void;
  onSaved: (r: Rule) => Promise<void>;
  onDuplicated: (r: Rule) => Promise<void>;
  onRemoved: () => Promise<void>;
}) {
  const client = useQueryClient();
  const base: RuleInput = saved ?? BLANK;
  // Null while untouched, so edits made elsewhere still show up.
  const [draft, setDraft] = useState<RuleInput | null>(null);
  const startedFrom = useRef<string | undefined>(undefined);
  const [errors, setErrors] = useState<Fields>({});
  const [clash, setClash] = useState(false);
  const [busy, setBusy] = useState(false);
  const [removing, setRemoving] = useState(false);
  const value = draft ?? base;
  const dirty = draft !== null && !same(draft, base);
  const canSave = (dirty || !saved) && !busy;
  const then: Then = value.closeCode > 0 ? "close" : value.repeatMs > 0 ? "repeat" : "stay";

  useEffect(() => {
    onDirty(dirty);
    return () => onDirty(false);
  }, [dirty, onDirty]);

  const set = (patch: Partial<RuleInput>) => {
    if (draft === null) startedFrom.current = saved?.rev;
    setDraft((d) => ({ ...(d ?? base), ...patch }));
    setErrors((e) => Object.fromEntries(Object.entries(e).filter(([k]) => !(k in patch))));
  };

  const save = async (overwrite = false) => {
    if (!canSave) return;
    setBusy(true);
    setErrors({});
    const sent = clean(value);
    try {
      const r = saved ? await sockets.updateRule(saved.id, sent, overwrite ? undefined : startedFrom.current) : await sockets.createRule(endpoint.id, sent);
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

  const act = (fn: () => Promise<void>) => fn().catch((e: Error) => void toast.error(e.message));
  const edit = (i: number, patch: Partial<Outgoing>) => set({ messages: value.messages.map((m, j) => (j === i ? { ...m, ...patch } : m)) });
  const swap = (i: number, by: number) => {
    const messages = [...value.messages];
    [messages[i], messages[i + by]] = [messages[i + by], messages[i]];
    set({ messages });
  };
  // "Message 2: Not valid JSON" marks that message's editor.
  const badMessage = Number(/^Message (\d+):/.exec(errors.messages ?? "")?.[1]) - 1;

  return (
    <section aria-label="Rule editor" className="flex min-w-0 flex-1 flex-col lg:overflow-y-auto">
      {clash && (
        <Dialog title="Someone else changed this rule" description="They saved it while you were editing. Your changes are still here and not live yet." onClose={() => setClash(false)}>
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={() => setClash(false)}>
              Keep editing
            </Button>
            <Button
              onClick={async () => {
                setClash(false);
                setDraft(null);
                await client.invalidateQueries({ queryKey: ["socket", endpoint.id] });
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
          aria-label="Rule name"
          aria-invalid={!!errors.name}
          value={value.name}
          onChange={(e) => set({ name: e.target.value })}
          placeholder={saved ? "Untitled" : "Name this rule"}
          autoComplete="off"
          className="field -ml-3 min-w-0 flex-1 basis-40 border-transparent bg-transparent text-base font-medium tracking-tight"
        />
        {saved && !dirty && (
          <>
            <IconButton label="Duplicate rule" onClick={() => act(async () => onDuplicated(await sockets.duplicateRule(saved.id)))}>
              <CopyPlus size={15} />
            </IconButton>
            <IconButton label="Delete rule" onClick={() => setRemoving(true)}>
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
            <span>This rule is never used. “{hiddenBy.name || "Untitled"}” above it always matches. Move this one up to use it.</span>
          </p>
        )}

        <div>
          <h3 className="mb-3 text-base font-medium tracking-tight">When</h3>
          <Choice name="on" label="When" options={TRIGGERS} value={value.on} onChange={(on) =>
              // There is no message at the handshake; drop the starter condition on one.
              set({ on, ...(on === "message" ? {} : { conditions: value.conditions.filter((c) => c.source !== "body" || c.value !== "") }) })
            } />
          <Message error={errors.on} hint={HELP[value.on]} />
          <div className="mt-5">
            <Conditions value={value.conditions} onChange={(conditions) => set({ conditions })} path={endpoint.path} error={errors.conditions} />
          </div>
          {value.on === "message" && (
            <div className="mt-5">
              <h4 className="mb-1.5 text-muted">Whole message</h4>
              <Choice name="match" label="Whole message" options={RULES.map((r) => [r.mode, r.mode === "any" ? "Anything" : r.label])} value={value.matchMode} onChange={(matchMode) => set({ matchMode, ...(value.matchBody ? {} : { matchBody: "{}" }) })} />
              <Message error={errors.matchMode} hint={value.matchMode === "any" ? "The conditions above decide." : ruleOf(value.matchMode).help.replace("JSON body", "message").replace("The body", "The message")} />
              {value.matchMode !== "any" && (
                <div className="mt-4">
                  <CodeEditor
                    label={value.matchMode === "schema" ? "JSON Schema" : "Message to match"}
                    value={value.matchBody}
                    onChange={(matchBody) => set({ matchBody })}
                    language={value.matchMode !== "exact" || /^\s*[[{"]/.test(value.matchBody) ? "json" : "text"}
                    invalid={!!errors.matchBody}
                    minHeight="80px"
                  />
                  <Message error={errors.matchBody} />
                </div>
              )}
            </div>
          )}
        </div>

        <div>
          <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
            <h3 className="text-base font-medium tracking-tight">{value.on === "refuse" ? "Answer with" : "Send"}</h3>
            <Choice name="format" label="Format" options={FORMATS} value={value.format} onChange={(format) => set({ format })} />
          </div>

          {value.on === "refuse" ? (
            <div className="space-y-4">
              <div className="w-48">
                <Field id="ws-status" label="Status" error={errors.status} hint={STATUS[value.status]}>
                  <NumberInput id="ws-status" value={value.status} onChange={(status) => set({ status })} invalid={!!errors.status} />
                </Field>
              </div>
              <BodyEditor label="Body" value={value.body} onChange={(body) => set({ body })} format={value.format} template={value.template} path={endpoint.path} conditions={value.conditions} invalid={!!errors.body} />
              <Message error={errors.body} hint="Browsers hide the status and body from the page. It only sees that connecting failed." />
            </div>
          ) : (
            <>
              <ol className="space-y-4">
                {value.messages.map((m, i) => (
                  <li key={i}>
                    <div className="flex items-start gap-1">
                      <div className="min-w-0 flex-1">
                        <BodyEditor label={`Message ${i + 1}`} value={m.body} onChange={(body) => edit(i, { body })} format={value.format} template={value.template} path={endpoint.path} conditions={value.conditions} invalid={badMessage === i}>
                          <span className="tabular-nums">{i + 1}.</span>
                          <span>after</span>
                          <NumberInput label={`Delay of message ${i + 1} in ms`} className="h-8 w-20" value={m.delayMs} onChange={(delayMs) => edit(i, { delayMs })} />
                          <span>ms</span>
                        </BodyEditor>
                      </div>
                      <div className="flex flex-col">
                        <IconButton label={`Remove message ${i + 1}`} onClick={() => set({ messages: value.messages.filter((_, j) => j !== i) })}>
                          <X size={15} />
                        </IconButton>
                        {value.messages.length > 1 && (
                          <>
                            <IconButton label={`Move message ${i + 1} up`} disabled={i === 0} onClick={() => swap(i, -1)}>
                              <ArrowUp size={14} />
                            </IconButton>
                            <IconButton label={`Move message ${i + 1} down`} disabled={i === value.messages.length - 1} onClick={() => swap(i, 1)}>
                              <ArrowDown size={14} />
                            </IconButton>
                          </>
                        )}
                      </div>
                    </div>
                  </li>
                ))}
              </ol>
              <Message error={errors.messages} />
              <Button className="mt-3" onClick={() => set({ messages: [...value.messages, { body: value.format === "json" ? "{}" : "", delayMs: value.messages.length ? 1000 : 0 }] })}>
                <Plus size={14} /> Add message
              </Button>
            </>
          )}
          <div className="mt-5">
            <Toggle checked={value.template} onChange={(template) => set({ template })}>
              Fill in placeholders
              <span className="mt-0.5 block text-xs text-pretty text-faint">
                <span className="font-mono">{"{{body.type}}"}</span> is a field of the app's message. Turn it off to send double braces as written.
              </span>
            </Toggle>
          </div>
        </div>

        {value.on !== "refuse" && (
          <div>
            <h3 className="mb-3 text-base font-medium tracking-tight">Then</h3>
            <Choice
              name="then"
              label="Then"
              options={[
                ["stay", "Stay open"],
                ["repeat", "Repeat"],
                ["close", "Close the connection"],
              ]}
              value={then}
              onChange={(t) => set({ repeatMs: t === "repeat" ? 1000 : 0, closeCode: t === "close" ? 1000 : 0, closeReason: "" })}
            />
            {then === "repeat" && (
              <div className="mt-4 w-48">
                <Field id="ws-repeat" label="Pause between rounds (ms)" error={errors.repeatMs}>
                  {/* Emptied, it stays at 1 so that the choice above doesn't jump. */}
                  <NumberInput id="ws-repeat" value={value.repeatMs} onChange={(n) => set({ repeatMs: n || 1 })} invalid={!!errors.repeatMs} />
                </Field>
              </div>
            )}
            {then === "close" && (
              <div className="mt-4 grid gap-4 sm:grid-cols-[9rem_minmax(0,1fr)]">
                <Field id="ws-code" label="Code" error={errors.closeCode} hint="1000 normal, 1011 error">
                  <NumberInput id="ws-code" value={value.closeCode} onChange={(n) => set({ closeCode: n || 1 })} invalid={!!errors.closeCode} />
                </Field>
                <Field id="ws-reason" label="Reason" error={errors.closeReason}>
                  <input id="ws-reason" className="field" value={value.closeReason} onChange={(e) => set({ closeReason: e.target.value })} placeholder="Optional" autoComplete="off" aria-invalid={!!errors.closeReason} />
                </Field>
              </div>
            )}
          </div>
        )}
        <p className="text-xs text-faint pointer-coarse:hidden">
          <Kbd>{MOD}S</Kbd> saves. Apps that are connected get the change too.
        </p>
      </div>

      {removing && saved && (
        <Confirm
          title={`Delete “${saved.name || "Untitled"}”?`}
          description="This can't be undone."
          action="Delete rule"
          onClose={() => setRemoving(false)}
          onConfirm={() =>
            act(async () => {
              await sockets.deleteRule(saved.id);
              await onRemoved();
            })
          }
        />
      )}
    </section>
  );
}
