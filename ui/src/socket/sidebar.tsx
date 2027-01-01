import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Download, Ellipsis, Plus, Upload } from "lucide-react";
import { DropdownMenu as M } from "radix-ui";
import { useRef, useState, type FormEvent } from "react";
import { NavLink, useNavigate } from "react-router";
import { toast } from "sonner";
import { ApiError, type Project } from "../api";
import { plural } from "../lib";
import { Button, Confirm, Dialog, Field, IconButton } from "../ui";
import { sockets, socketUrl, type SocketEndpoint } from "./api";

/** The project's WebSocket endpoints, below the HTTP ones. */
export function SocketList({ project, filter, onPick }: { project: Project; filter: string; onPick: () => void }) {
  const client = useQueryClient();
  const [adding, setAdding] = useState(false);
  const [file, setFile] = useState<string | null>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useQuery({ queryKey: ["sockets", project.id], queryFn: () => sockets.endpoints(project.id) });
  const shown = list.data?.filter((e) => `ws ${e.path}`.toLowerCase().includes(filter));
  const item = "flex h-8 items-center gap-2 rounded px-2 outline-none data-highlighted:bg-line-strong pointer-coarse:h-11";

  return (
    <section aria-label="WebSockets" className="mt-3 border-t border-line pt-2">
      <div className="flex items-center pl-2">
        <h2 className="flex-1 text-xs text-faint">WebSockets</h2>
        <M.Root>
          <M.Trigger asChild>
            <IconButton label="Import or export WebSockets">
              <Ellipsis size={15} />
            </IconButton>
          </M.Trigger>
          <M.Portal>
            <M.Content align="end" sideOffset={4} className="z-50 w-56 animate-pop rounded-lg border border-line-strong bg-raised p-1">
              <M.Item asChild>
                <a href={sockets.exportUrl(project.id)} download={`${project.name}.websockets.json`} className={item}>
                  <Download size={14} /> Export WebSockets
                </a>
              </M.Item>
              <M.Item className={item} onSelect={() => input.current?.click()}>
                <Upload size={14} /> Import WebSockets…
              </M.Item>
              <p className="px-2 py-1.5 text-xs text-faint">These have a file of their own. The project export has HTTP endpoints only.</p>
            </M.Content>
          </M.Portal>
        </M.Root>
        <IconButton label="New WebSocket endpoint" onClick={() => setAdding(true)}>
          <Plus size={16} />
        </IconButton>
      </div>
      {shown?.map((e) => (
        <NavLink
          key={e.id}
          to={`/p/${project.id}/ws/${e.id}`}
          onClick={onPick}
          title={`WS ${e.path}`}
          className="flex h-8 items-center gap-2 rounded-md px-2 font-mono text-[13px] text-muted transition-colors hover:bg-panel hover:text-ink aria-[current=page]:bg-raised aria-[current=page]:text-ink pointer-coarse:h-11"
        >
          <span className="w-14 shrink-0 text-[11px] text-faint">WS</span>
          <span className="truncate">{e.path}</span>
        </NavLink>
      ))}
      {list.error && <p className="px-2 py-1 text-danger">{list.error.message}</p>}
      {list.data?.length === 0 && <p className="px-2 py-1 text-faint">None yet.</p>}

      <input
        ref={input}
        type="file"
        accept=".json,application/json"
        aria-label="WebSocket mocks file"
        className="hidden"
        onChange={async (e) => {
          const picked = e.target.files?.[0];
          e.target.value = ""; // so the same file can be picked again
          if (picked) setFile(await picked.text());
        }}
      />
      {file !== null && (
        <Confirm
          title={`Import WebSockets into ${project.name}?`}
          description="Endpoints with the same path are replaced. The others stay."
          action="Import"
          onClose={() => setFile(null)}
          onConfirm={async () => {
            try {
              const { endpoints } = await sockets.importFile(project.id, file);
              await Promise.all([client.invalidateQueries({ queryKey: ["sockets"] }), client.invalidateQueries({ queryKey: ["socket"] })]);
              toast.success(`Imported ${plural(endpoints, "WebSocket endpoint")}`);
            } catch (e) {
              toast.error("Nothing was imported", { description: (e as Error).message, duration: 10000 });
            }
            setFile(null);
          }}
        />
      )}
      {adding && <SocketDialog project={project} onClose={() => setAdding(false)} onSaved={onPick} />}
    </section>
  );
}

export function SocketDialog({ project, endpoint, onClose, onSaved }: { project: Project; endpoint?: SocketEndpoint; onClose: () => void; onSaved?: () => void }) {
  const [path, setPath] = useState(endpoint?.path ?? "");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string>();
  const client = useQueryClient();
  const navigate = useNavigate();

  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setError(undefined);
    try {
      const saved = endpoint ? await sockets.updateEndpoint(endpoint.id, path) : await sockets.createEndpoint(project.id, path);
      await Promise.all([client.invalidateQueries({ queryKey: ["sockets", project.id] }), client.invalidateQueries({ queryKey: ["socket", saved.id] })]);
      onClose();
      if (!endpoint) {
        onSaved?.();
        navigate(`/p/${project.id}/ws/${saved.id}`);
      }
    } catch (err) {
      const { fields, message } = err as ApiError;
      setError(fields?.path ?? message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      title={endpoint ? "Edit WebSocket endpoint" : "New WebSocket endpoint"}
      description={endpoint ? "Apps that are connected to the old path are disconnected." : "It sends every message back until you change it."}
      onClose={onClose}
    >
      <form onSubmit={submit} noValidate>
        <Field id="socket-path" label="Path" error={error} hint={<span className="font-mono break-all">{socketUrl(project.name, `/${path.trim().replace(/^\/+/, "")}`)}</span>}>
          <input
            id="socket-path"
            className="field font-mono"
            value={path}
            onChange={(e) => setPath(e.target.value)}
            placeholder="/orders/{id}"
            autoComplete="off"
            autoCapitalize="off"
            spellCheck={false}
            aria-invalid={!!error}
            aria-describedby="socket-path-msg"
            autoFocus
          />
        </Field>
        <div className="mt-6 flex justify-end gap-2">
          <Button variant="ghost" onClick={onClose}>
            Cancel
          </Button>
          <Button variant="primary" type="submit" disabled={busy}>
            {endpoint ? "Save" : "Create endpoint"}
          </Button>
        </div>
      </form>
    </Dialog>
  );
}
