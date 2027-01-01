import { ArrowDown, ArrowUp, ListPlus, Plus, Search, Trash2 } from "lucide-react";
import { memo, useCallback, useDeferredValue, useEffect, useMemo, useRef, useState, type KeyboardEvent } from "react";
import type { Condition } from "../api";
import { plural } from "../lib";
import { Button, IconButton } from "../ui";
import type { Format, Message } from "./api";
import { BodyEditor, NumberInput } from "./parts";

/** A code editor gets slow with more than this in it. */
const HEAVY = 100_000;

const size = (n: number) => (n < 1000 ? "" : n < 1e6 ? `${Math.round(n / 1000)} KB` : `${(n / 1e6).toFixed(1)} MB`);
const wait = (ms: number) => (ms < 1000 ? `${ms} ms` : `${+(ms / 1000).toFixed(1)} s`);

/**
 * The messages a rule sends. Recordings have hundreds, so they are one line
 * each in a box that scrolls by itself, and only the chosen one has an editor.
 */
export function Messages({ value, onChange, format, template, path, conditions, bad }: {
  value: Message[];
  onChange: (m: Message[]) => void;
  format: Format;
  template: boolean;
  path: string;
  conditions: Condition[];
  /** Index of the message that the server refused, or NaN. */
  bad: number;
}) {
  const [chosen, setChosen] = useState(0);
  const [query, setQuery] = useState("");
  const [added, setAdded] = useState(0); // counts up, to put the cursor in a new message
  const list = useRef<HTMLOListElement>(null);
  const panel = useRef<HTMLDivElement>(null);
  const at = Math.min(chosen, value.length - 1);
  const message = value[at];

  const wanted = useDeferredValue(query.trim().toLowerCase());
  const shown = useMemo(() => value.map((m, i) => ({ m, i })).filter(({ m }) => !wanted || m.body.toLowerCase().includes(wanted)), [value, wanted]);
  const total = useMemo(() => value.reduce((sum, m) => sum + m.delayMs, 0), [value]);

  useEffect(() => {
    if (bad >= 0) setChosen(bad);
  }, [bad]);

  // Scrolls the box only. scrollIntoView would move the page as well.
  useEffect(() => {
    const box = list.current;
    const row = box?.querySelector<HTMLElement>("[aria-current]")?.parentElement;
    if (!box || !row) return;
    if (row.offsetTop < box.scrollTop) box.scrollTop = row.offsetTop;
    else if (row.offsetTop + row.offsetHeight > box.scrollTop + box.clientHeight) box.scrollTop = row.offsetTop + row.offsetHeight - box.clientHeight;
  }, [at, value.length, wanted]);

  useEffect(() => {
    if (!added) return;
    panel.current?.scrollIntoView({ block: "nearest" });
    // The editor is created a moment after it is rendered.
    const timer = setTimeout(() => panel.current?.querySelector<HTMLElement>(".cm-content")?.focus({ preventScroll: true }), 30);
    return () => clearTimeout(timer);
  }, [added]);

  const insert = (i: number) => {
    // Empty, so that pasting doesn't end up next to something.
    onChange([...value.slice(0, i), { body: "", delayMs: value.length ? 1000 : 0 }, ...value.slice(i)]);
    setQuery("");
    setChosen(i);
    setAdded((n) => n + 1);
  };
  const edit = (patch: Partial<Message>) => onChange(value.map((m, i) => (i === at ? { ...m, ...patch } : m)));
  const move = (by: number) => {
    const next = [...value];
    [next[at], next[at + by]] = [next[at + by], next[at]];
    onChange(next);
    setChosen(at + by);
  };

  const choose = useCallback((i: number) => setChosen(i), []);
  const onKeyDown = (e: KeyboardEvent) => {
    const here = shown.findIndex((s) => s.i === at);
    const to = { ArrowDown: here + 1, ArrowUp: here - 1, Home: 0, End: shown.length - 1 }[e.key];
    if (to === undefined) return;
    e.preventDefault();
    const next = shown[Math.max(0, Math.min(to, shown.length - 1))];
    if (!next) return;
    setChosen(next.i);
    list.current?.querySelector<HTMLElement>(`[data-row="${next.i}"]`)?.focus({ preventScroll: true });
  };
  const reachable = shown.some((s) => s.i === at) ? at : shown[0]?.i; // one tab stop for the whole list

  return (
    <div>
      <div className="mb-2 flex flex-wrap items-center gap-2">
        <p className="mr-auto text-muted">
          {plural(value.length, "message")}
          {value.length > 1 && <span className="text-faint">, sent over {wait(total)}</span>}
        </p>
        {value.length > 10 && (
          <label className="relative w-full sm:w-44">
            <Search size={14} className="absolute top-2 left-2.5 text-faint pointer-coarse:top-3" />
            <input type="search" aria-label="Find a message" placeholder="Find" className="field h-8 pl-8 pointer-coarse:h-11" value={query} onChange={(e) => setQuery(e.target.value)} />
          </label>
        )}
        <Button onClick={() => insert(value.length)}>
          <Plus size={14} /> Add message
        </Button>
      </div>

      {value.length > 1 && (
        <ol ref={list} aria-label="Messages" onKeyDown={onKeyDown} className="relative max-h-72 overflow-y-auto rounded-md border border-line-strong p-1">
          {shown.map(({ m, i }) => (
            <Row key={i} index={i} body={m.body} delayMs={m.delayMs} current={i === at} bad={i === bad} tabIndex={i === reachable ? 0 : -1} onChoose={choose} />
          ))}
          {shown.length === 0 && <li className="px-2 py-1.5 text-faint">No message contains “{query.trim()}”.</li>}
        </ol>
      )}

      {message && (
        <div ref={panel} role="group" aria-label={`Message ${at + 1}`} className={value.length > 1 ? "mt-4" : ""}>
          <div className="flex items-center">
            <h4 className="mr-auto font-medium tabular-nums">{value.length > 1 ? `Message ${at + 1} of ${value.length}` : "Message 1"}</h4>
            {value.length > 1 && (
              <>
                <IconButton label="Insert a message below" onClick={() => insert(at + 1)}>
                  <ListPlus size={15} />
                </IconButton>
                <IconButton label={`Move message ${at + 1} up`} disabled={at === 0} onClick={() => move(-1)}>
                  <ArrowUp size={14} />
                </IconButton>
                <IconButton label={`Move message ${at + 1} down`} disabled={at === value.length - 1} onClick={() => move(1)}>
                  <ArrowDown size={14} />
                </IconButton>
              </>
            )}
            <IconButton label={`Remove message ${at + 1}`} onClick={() => onChange(value.filter((_, i) => i !== at))}>
              <Trash2 size={15} />
            </IconButton>
          </div>
          {/* A new key gives each message its own undo history. */}
          <Body key={`${at}/${value.length}`} label={`Message ${at + 1}`} body={message.body} onChange={(body) => edit({ body })} format={format} template={template} path={path} conditions={conditions} invalid={bad === at}>
            <span>Send after</span>
            <NumberInput label={`Delay of message ${at + 1} in ms`} className="h-8 w-20" value={message.delayMs} onChange={(delayMs) => edit({ delayMs })} />
            <span>ms</span>
          </Body>
        </div>
      )}
    </div>
  );
}

/** Rows off screen are skipped by the browser, and unchanged ones by React. */
const Row = memo(function Row({ index, body, delayMs, current, bad, tabIndex, onChoose }: { index: number; body: string; delayMs: number; current: boolean; bad: boolean; tabIndex: number; onChoose: (i: number) => void }) {
  return (
    <li className="h-8 [contain-intrinsic-size:auto_32px] [content-visibility:auto] pointer-coarse:h-11 pointer-coarse:[contain-intrinsic-size:auto_44px]">
      <button
        type="button"
        data-row={index}
        tabIndex={tabIndex}
        aria-current={current || undefined}
        onClick={() => onChoose(index)}
        className={`flex h-full w-full items-center gap-3 rounded px-2 text-left -outline-offset-2 ${current ? "bg-raised" : "hover:bg-panel"}`}
      >
        <span className={`w-8 shrink-0 text-right text-xs tabular-nums ${bad ? "text-danger" : "text-faint"}`}>{index + 1}</span>
        <span className={`min-w-0 flex-1 truncate font-mono text-[13px] ${bad ? "text-danger" : current ? "text-ink" : "text-muted"}`}>{body.slice(0, 300).replace(/\s+/g, " ") || "Empty"}</span>
        <span className="shrink-0 text-xs text-faint tabular-nums">{size(body.length)}</span>
        <span className="w-14 shrink-0 text-right text-xs text-faint tabular-nums">+{wait(delayMs)}</span>
      </button>
    </li>
  );
});

function Body({ label, body, onChange, children, ...rest }: Omit<Parameters<typeof BodyEditor>[0], "value"> & { body: string }) {
  const [open, setOpen] = useState(body.length <= HEAVY);
  if (open)
    return (
      <BodyEditor label={label} value={body} onChange={onChange} {...rest}>
        {children}
      </BodyEditor>
    );
  return (
    <div>
      <div className="mb-1.5 flex min-h-8 items-center gap-2 text-muted">{children}</div>
      <div className="rounded-md border border-line-strong p-3">
        <p className="line-clamp-4 font-mono text-[13px] break-all text-muted">{body.slice(0, 600)}…</p>
        <div className="mt-3 flex flex-wrap items-center gap-3">
          <Button onClick={() => setOpen(true)}>Edit anyway</Button>
          <span className="text-xs text-faint">This message is {size(body.length)}. Editing it can be slow.</span>
        </div>
      </div>
    </div>
  );
}
