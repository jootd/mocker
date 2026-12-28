import { useQueryClient } from "@tanstack/react-query";
import { Switch } from "radix-ui";
import { useState, type FormEvent, type ReactNode } from "react";
import { useNavigate } from "react-router";
import { toast } from "sonner";
import { api, ApiError, type Endpoint, type Fields, type Project } from "./api";
import { METHODS, mockUrl } from "./lib";
import { Button, Dialog, Field, Message } from "./ui";

/** Submit state shared by the small forms: field errors inline, the rest as a toast. */
function useSubmit(run: () => Promise<void>) {
  const [busy, setBusy] = useState(false);
  const [errors, setErrors] = useState<Fields>({});
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErrors({});
    try {
      await run();
    } catch (err) {
      const e = err as ApiError;
      if (e.fields && Object.keys(e.fields).length) setErrors(e.fields);
      else toast.error(e.message);
    } finally {
      setBusy(false);
    }
  };
  return { busy, errors, submit };
}

function Actions({ busy, onClose, children }: { busy: boolean; onClose: () => void; children: ReactNode }) {
  return (
    <div className="mt-6 flex justify-end gap-2">
      <Button variant="ghost" onClick={onClose}>
        Cancel
      </Button>
      <Button variant="primary" type="submit" disabled={busy}>
        {children}
      </Button>
    </div>
  );
}

export function ProjectDialog({ project, onClose }: { project?: Project; onClose: () => void }) {
  const [name, setName] = useState(project?.name ?? "");
  const [cors, setCors] = useState(project?.cors ?? false);
  const client = useQueryClient();
  const navigate = useNavigate();
  const { busy, errors, submit } = useSubmit(async () => {
    const saved = project ? await api.updateProject(project.id, { name, cors }) : await api.createProject({ name, cors });
    await client.invalidateQueries({ queryKey: ["projects"] });
    onClose();
    if (!project) navigate(`/p/${saved.id}`);
  });
  return (
    <Dialog
      title={project ? "Project settings" : "New project"}
      onClose={onClose}
    >
      <form onSubmit={submit} noValidate>
        <Field
          id="project-name"
          label="Name"
          error={errors.name}
          hint={<span className="font-mono break-all">{mockUrl(name.trim() || "name", "/…")}</span>}
        >
          <input
            id="project-name"
            className="field font-mono"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="payments"
            autoComplete="off"
            spellCheck={false}
            aria-invalid={!!errors.name}
            aria-describedby="project-name-msg"
          />
        </Field>
        {project && name.trim() !== project.name && <p className="mt-1.5 text-xs text-muted">Mock URLs change with the name. The old ones will answer 404.</p>}
        <label className="mt-5 flex cursor-pointer items-start gap-4">
          <span className="flex-1">
            Allow browser calls from any origin
            <span id="cors-help" className="mt-0.5 block text-xs text-pretty text-faint">
              Adds CORS headers and answers preflight requests. Turn it on when a web app on another host or port calls these mocks.
            </span>
          </span>
          <Switch.Root
            checked={cors}
            onCheckedChange={setCors}
            aria-describedby="cors-help"
            className="mt-0.5 h-5 w-9 shrink-0 rounded-full bg-line-strong p-0.5 transition-colors data-[state=checked]:bg-accent"
          >
            <Switch.Thumb className="block size-4 rounded-full bg-ink transition-transform data-[state=checked]:translate-x-4 data-[state=checked]:bg-accent-ink" />
          </Switch.Root>
        </label>
        <Actions busy={busy} onClose={onClose}>
          {project ? "Save" : "Create project"}
        </Actions>
      </form>
    </Dialog>
  );
}

export function EndpointDialog({ project, endpoint, onClose }: { project: Project; endpoint?: Endpoint; onClose: () => void }) {
  const [method, setMethod] = useState(endpoint?.method ?? "GET");
  const [path, setPath] = useState(endpoint?.path ?? "");
  const client = useQueryClient();
  const navigate = useNavigate();
  const { busy, errors, submit } = useSubmit(async () => {
    const saved = endpoint
      ? await api.updateEndpoint(endpoint.id, { method, path })
      : await api.createEndpoint(project.id, { method, path });
    await Promise.all([
      client.invalidateQueries({ queryKey: ["endpoints", project.id] }),
      client.invalidateQueries({ queryKey: ["projects"] }),
      endpoint && client.invalidateQueries({ queryKey: ["endpoint", endpoint.id] }),
    ]);
    onClose();
    if (!endpoint) navigate(`/p/${project.id}/e/${saved.id}`);
  });
  return (
    <Dialog
      title={endpoint ? "Edit endpoint" : "New endpoint"}
      description={endpoint ? undefined : "It answers 200 with an empty object until you change it."}
      onClose={onClose}
    >
      <form onSubmit={submit} noValidate>
        <fieldset>
          <legend className="mb-1.5 text-muted">Method</legend>
          <div className="flex flex-wrap gap-1.5">
            {METHODS.map((m) => (
              <label
                key={m}
                className="cursor-pointer rounded-md border border-line-strong px-2.5 py-1.5 font-mono text-xs text-muted transition-colors hover:text-ink has-checked:border-accent has-checked:text-ink has-focus-visible:outline-2 has-focus-visible:outline-offset-2 has-focus-visible:outline-accent pointer-coarse:py-3"
              >
                <input type="radio" name="method" className="sr-only" checked={method === m} onChange={() => setMethod(m)} />
                {m}
              </label>
            ))}
          </div>
          <Message error={errors.method} />
        </fieldset>
        <div className="mt-4">
          <Field id="endpoint-path" label="Path" error={errors.path} hint="Use {name} for a segment that can be anything, like /users/{id}.">
            <input
              id="endpoint-path"
              className="field font-mono"
              value={path}
              onChange={(e) => setPath(e.target.value)}
              placeholder="/users/{id}"
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              aria-invalid={!!errors.path}
              aria-describedby="endpoint-path-msg"
              autoFocus
            />
          </Field>
        </div>
        <Actions busy={busy} onClose={onClose}>
          {endpoint ? "Save" : "Create endpoint"}
        </Actions>
      </form>
    </Dialog>
  );
}
