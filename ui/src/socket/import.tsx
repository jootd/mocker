import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useState, type FormEvent } from "react";
import { toast } from "sonner";
import type { Project } from "../api";
import { plural } from "../lib";
import { Button, Confirm, Dialog } from "../ui";
import { sockets, type Converted, type RuleInput, type SocketEndpoint } from "./api";
import { Choice } from "./parts";

const isMockerFile = (text: string) => {
  try {
    return !!JSON.parse(text)?.mockerSockets;
  } catch {
    return false; // YAML, or nothing we know; the server will say
  }
};

/** Recordings are big and full of cookies. Only the WebSocket parts leave the browser. */
const slim = (text: string) => {
  try {
    const { creator, entries } = JSON.parse(text)?.log ?? {};
    if (!Array.isArray(entries)) return text;
    return JSON.stringify({
      log: {
        creator: { name: creator?.name },
        entries: entries
          .filter((e) => e?._webSocketMessages?.length)
          .map((e) => ({ startedDateTime: e.startedDateTime, request: { url: e.request?.url }, _webSocketMessages: e._webSocketMessages })),
      },
    });
  } catch {
    return text;
  }
};

/** Imports Mocker's own file right away, and shows what others would become. */
export function ImportSockets({ project, file, onClose }: { project: Project; file: string; onClose: () => void }) {
  const client = useQueryClient();
  const save = async (content: string) => {
    const { endpoints } = await sockets.importFile(project.id, content);
    await Promise.all([client.invalidateQueries({ queryKey: ["sockets"] }), client.invalidateQueries({ queryKey: ["socket"] })]);
    toast.success(`Imported ${plural(endpoints, "WebSocket endpoint")}`);
  };
  const [own] = useState(() => isMockerFile(file));
  if (!own) return <Preview project={project} file={file} save={save} onClose={onClose} />;
  return (
    <Confirm
      title={`Import WebSockets into ${project.name}?`}
      description="Endpoints with the same path are replaced. The others stay."
      action="Import"
      onClose={onClose}
      onConfirm={async () => {
        try {
          await save(file);
        } catch (e) {
          toast.error("Nothing was imported", { description: (e as Error).message, duration: 10000 });
        }
        onClose();
      }}
    />
  );
}

type Side = "server" | "app";

function Preview({ project, file, save, onClose }: { project: Project; file: string; save: (content: string) => Promise<void>; onClose: () => void }) {
  const [side, setSide] = useState<Side>("server");
  const [content] = useState(() => slim(file));
  const existing = useQuery({ queryKey: ["sockets", project.id], queryFn: () => sockets.endpoints(project.id) });
  const { data, error } = useQuery({
    queryKey: ["socket-convert", project.id, side, content],
    queryFn: () => sockets.convert(project.id, content, side),
    retry: false,
    gcTime: 0,
    staleTime: Infinity,
  });
  return (
    <Dialog title={`Import ${data?.title || "WebSockets"} into ${project.name}`} description="Nothing is saved until you click Import." onClose={onClose}>
      {data?.kind !== "recording" && (data || side === "app") && (
        <div className="mb-5">
          <p className="mb-1.5 text-muted">This file describes</p>
          <Choice<Side>
            name="import-side"
            label="This file describes"
            options={[
              ["server", "The server"],
              ["app", "The app"],
            ]}
            value={side}
            onChange={setSide}
          />
          <p className="mt-1.5 text-xs text-faint">Nearly always the server. Switch if the messages below are the ones your app sends.</p>
        </div>
      )}
      {error && (
        <p role="alert" className="text-danger">
          {error.message}
        </p>
      )}
      {!data && !error && <p className="text-muted">Reading the file…</p>}
      {data ? (
        <Picker key={side} data={data} existing={existing.data ?? []} save={save} onClose={onClose} />
      ) : (
        <div className="mt-6 flex justify-end">
          <Button variant="ghost" onClick={onClose}>
            Close
          </Button>
        </div>
      )}
    </Dialog>
  );
}

const oneLine = (body: string) => body.replace(/\s+/g, " ").slice(0, 200);

const when = (r: RuleInput) => {
  if (r.on === "connect") return "An app connects";
  if (r.conditions.length > 0) return r.conditions.map((c) => `${c.name} is "${c.value}"`).join(", ");
  return r.matchMode === "any" ? "Any message" : oneLine(r.matchBody);
};

const samePath = (a: string, b: string) => a.replace(/\{[^}]*\}/g, "{}") === b.replace(/\{[^}]*\}/g, "{}");

function Picker({ data, existing, save, onClose }: { data: Converted; existing: SocketEndpoint[]; save: (content: string) => Promise<void>; onClose: () => void }) {
  const [paths, setPaths] = useState(() => data.endpoints.map((e) => e.path));
  // Keys of what is ticked: "0" is an endpoint, "0r1" its rule, "0u1" a message.
  const [on, setOn] = useState(
    () => new Set(data.endpoints.flatMap((e, i) => [`${i}`, ...e.rules.map((_, j) => `${i}r${j}`), ...(e.unprompted.length > 0 ? [`${i}u0`] : [])])),
  );
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const toggle = (key: string) =>
    setOn((old) => {
      const next = new Set(old);
      if (!next.delete(key)) next.add(key);
      return next;
    });

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    const endpoints = data.endpoints.flatMap((endpoint, i) => {
      if (!on.has(`${i}`)) return [];
      const rules: Partial<RuleInput>[] = endpoint.rules.filter((_, j) => on.has(`${i}r${j}`));
      const first = endpoint.unprompted.filter((_, j) => on.has(`${i}u${j}`));
      if (first.length > 0)
        rules.push({
          name: "Connected",
          on: "connect",
          format: first.some((u) => u.format === "text") ? "text" : "json",
          template: false,
          messages: first.map((u) => ({ body: u.body, delayMs: 0 })),
        });
      return [{ path: paths[i], rules }];
    });
    try {
      await save(JSON.stringify({ mockerSockets: 1, endpoints }));
      onClose();
    } catch (err) {
      setError((err as Error).message);
      setBusy(false);
    }
  };

  return (
    <form onSubmit={submit} noValidate>
      {data.endpoints.map((e, i) => (
        <section key={i} aria-label={e.path} className="mb-5 border-t border-line pt-4">
          <div className="flex items-center gap-3">
            <input type="checkbox" className="size-4 shrink-0 accent-accent" aria-label={`Import ${e.path}`} checked={on.has(`${i}`)} onChange={() => toggle(`${i}`)} />
            <input
              className="field font-mono text-[13px]"
              aria-label={`Path ${i + 1}`}
              value={paths[i]}
              disabled={!on.has(`${i}`)}
              onChange={(ev) => setPaths(paths.map((p, j) => (j === i ? ev.target.value : p)))}
              autoComplete="off"
              spellCheck={false}
            />
          </div>
          {on.has(`${i}`) && (
            <>
              {existing.some((x) => samePath(x.path, paths[i])) && <p className="mt-1.5 text-danger">This replaces the endpoint you already have, with all its rules.</p>}
              {e.rules.length > 0 && (
                <fieldset className="mt-4 min-w-0">
                  <legend className="mb-1 font-medium">Replies</legend>
                  {e.rules.map((r, j) => (
                    <Row key={j} checked={on.has(`${i}r${j}`)} onChange={() => toggle(`${i}r${j}`)} title={when(r)} text={`${plural(r.messages.length, "message")}: ${oneLine(r.messages[0]?.body ?? "")}`} />
                  ))}
                </fieldset>
              )}
              {e.unprompted.length > 0 && (
                <fieldset className="mt-4 min-w-0">
                  <legend className="font-medium">Sent by the server on its own</legend>
                  <p className="mb-1 text-muted">The file doesn't say when. Ticked ones are sent when an app connects.</p>
                  {e.unprompted.map((u, j) => (
                    <Row key={j} checked={on.has(`${i}u${j}`)} onChange={() => toggle(`${i}u${j}`)} title={u.name} text={oneLine(u.body)} />
                  ))}
                </fieldset>
              )}
            </>
          )}
        </section>
      ))}
      {(data.notes.length > 0 || data.kind === "recording") && (
        <section aria-label="Check these" className="border-t border-line pt-4">
          <h3 className="font-medium">Check these</h3>
          <ul className="mt-1 list-disc space-y-1 pl-5 break-words text-muted">
            {data.kind === "recording" && <li>Recorded messages can contain private data. Check them before you share these mocks.</li>}
            {data.notes.map((n) => (
              <li key={n}>{n}</li>
            ))}
          </ul>
        </section>
      )}
      {error && (
        <p role="alert" className="mt-4 text-danger">
          {error}
        </p>
      )}
      <div className="sticky -bottom-5 -mx-5 mt-5 -mb-5 flex justify-end gap-2 border-t border-line bg-panel px-5 py-4">
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        <Button variant="primary" type="submit" disabled={busy || !data.endpoints.some((_, i) => on.has(`${i}`))}>
          Import
        </Button>
      </div>
    </form>
  );
}

function Row({ checked, onChange, title, text }: { checked: boolean; onChange: () => void; title: string; text: string }) {
  return (
    <label className="flex cursor-pointer items-start gap-3 py-1.5 pointer-coarse:py-2.5">
      <input type="checkbox" className="mt-0.5 size-4 shrink-0 accent-accent" checked={checked} onChange={onChange} />
      <span className="min-w-0">
        <span className="block truncate" title={title}>
          {title}
        </span>
        <span className="block truncate font-mono text-xs text-faint" title={text}>
          {text}
        </span>
      </span>
    </label>
  );
}
