import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Command } from "cmdk";
import { Bot, ChevronsUpDown, Download, LogOut, Menu, Plus, ScrollText, Search, Settings2, Trash2, Upload, UserRound, Users } from "lucide-react";
import { Dialog as D, DropdownMenu as M } from "radix-ui";
import { useEffect, useState } from "react";
import { Link, Navigate, NavLink, Outlet, useNavigate, useOutletContext, useParams } from "react-router";
import { toast } from "sonner";
import { AgentDialog } from "./agent";
import { AccountDialog, PeopleDialog, useAuth } from "./auth";
import { api, type Endpoint, type Project } from "./api";
import { EndpointDialog, ProjectDialog } from "./dialogs";
import { useImport } from "./import";
import { mockUrl, MOD, plural } from "./lib";
import { SocketList } from "./socket/sidebar"; // websocket:
import { Button, Confirm, IconButton, Kbd } from "./ui";

const LAST = "mocker:last-project";
type Open = "new-project" | "settings" | "delete" | "new-endpoint" | "palette" | "import" | "agent" | "account" | "people" | null;
export type ShellContext = { project?: Project; endpoints?: Endpoint[]; open: (o: Open) => void };
export const useShell = () => useOutletContext<ShellContext>();

export function Shell() {
  const params = useParams();
  const navigate = useNavigate();
  const client = useQueryClient();
  const [dialog, setDialog] = useState<Open>(null);
  const [drawer, setDrawer] = useState(false);
  const importer = useImport();

  const projects = useQuery({ queryKey: ["projects"], queryFn: api.projects });
  const project = projects.data?.find((p) => p.id === Number(params.pid));
  const endpoints = useQuery({
    queryKey: ["endpoints", project?.id],
    queryFn: () => api.endpoints(project!.id),
    enabled: !!project,
  });

  useEffect(() => {
    if (project) localStorage.setItem(LAST, String(project.id));
  }, [project]);

  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if ((e.metaKey || e.ctrlKey) && e.key.toLowerCase() === "k") {
        e.preventDefault();
        setDialog((d) => (d === null ? "palette" : d === "palette" ? null : d));
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);

  if (projects.isPending) return null;
  if (projects.isError) {
    return (
      <Centered title="Mocker isn't answering" text={projects.error.message}>
        <Button variant="primary" onClick={() => projects.refetch()}>
          Try again
        </Button>
      </Centered>
    );
  }
  if (!project && projects.data.length > 0) {
    const last = Number(localStorage.getItem(LAST));
    const target = projects.data.find((p) => p.id === last) ?? projects.data[0];
    return <Navigate to={`/p/${target.id}`} replace />;
  }
  if (!project && params.pid) return <Navigate to="/" replace />;

  const open = (o: Open) => {
    setDrawer(false);
    setDialog(o === "import" ? null : o);
    if (o === "import") importer.pick();
  };
  const close = () => setDialog(null);
  const sidebar = project && (
    <Sidebar
      project={project}
      projects={projects.data}
      endpoints={endpoints.data}
      error={endpoints.error?.message}
      open={open}
      onPick={() => setDrawer(false)}
    />
  );

  return (
    <div className="flex h-full flex-col md:flex-row">
      {project && (
        <>
          <aside className="hidden w-72 shrink-0 border-r border-line bg-rail md:block">{sidebar}</aside>
          <div className="flex items-center gap-1 border-b border-line bg-rail px-2 py-1 md:hidden">
            <D.Root open={drawer} onOpenChange={setDrawer}>
              <D.Trigger asChild>
                <IconButton label="Show endpoints">
                  <Menu size={18} />
                </IconButton>
              </D.Trigger>
              <D.Portal>
                <D.Overlay className="fixed inset-0 z-30 animate-fade bg-rail/75" />
                <D.Content aria-describedby={undefined} className="fixed inset-y-0 left-0 z-30 w-[85vw] max-w-80 animate-slide border-r border-line-strong bg-rail">
                  <D.Title className="sr-only">Endpoints</D.Title>
                  {sidebar}
                </D.Content>
              </D.Portal>
            </D.Root>
            <span className="truncate font-medium">{project.name}</span>
          </div>
        </>
      )}
      <main className="min-h-0 min-w-0 flex-1">
        <Outlet context={{ project, endpoints: endpoints.data, open } satisfies ShellContext} />
      </main>

      {importer.element}
      {dialog === "account" && <AccountDialog onClose={close} />}
      {dialog === "people" && <PeopleDialog onClose={close} />}
      {dialog === "agent" && <AgentDialog onClose={close} />}
      {dialog === "new-project" && <ProjectDialog onClose={close} />}
      {project && dialog === "settings" && <ProjectDialog project={project} onClose={close} />}
      {project && dialog === "new-endpoint" && <EndpointDialog project={project} onClose={close} />}
      {project && dialog === "palette" && <Palette project={project} projects={projects.data} endpoints={endpoints.data ?? []} open={open} />}
      {project && dialog === "delete" && (
        <Confirm
          title={`Delete ${project.name}?`}
          description={
            project.endpoints > 0
              ? `Its ${plural(project.endpoints, "endpoint")} and all their responses go too, and stop answering right away. This can't be undone.`
              : "This can't be undone."
          }
          action="Delete project"
          onClose={close}
          onConfirm={async () => {
            try {
              await api.deleteProject(project.id);
              close();
              navigate("/");
              await client.invalidateQueries({ queryKey: ["projects"] });
            } catch (e) {
              toast.error((e as Error).message);
            }
          }}
        />
      )}
    </div>
  );
}

function Sidebar({ project, projects, endpoints, error, open, onPick }: { project: Project; projects: Project[]; endpoints?: Endpoint[]; error?: string; open: (o: Open) => void; onPick: () => void }) {
  const [filter, setFilter] = useState("");
  const auth = useAuth();
  const q = filter.trim().toLowerCase();
  const shown = endpoints?.filter((e) => `${e.method} ${e.path}`.toLowerCase().includes(q));
  const item = "flex h-8 items-center gap-2 rounded px-2 outline-none data-highlighted:bg-line-strong pointer-coarse:h-11";

  return (
    <div className="flex h-full flex-col">
      <div className="p-2">
        <M.Root>
          <M.Trigger className="flex h-10 w-full items-center gap-2.5 rounded-md px-2 text-left transition-colors hover:bg-raised data-[state=open]:bg-raised">
            <img src={`${import.meta.env.BASE_URL}icon.svg`} alt="" className="size-6" />
            <span className="min-w-0 flex-1 truncate font-medium tracking-tight">{project.name}</span>
            <ChevronsUpDown size={14} className="text-faint" />
          </M.Trigger>
          <M.Portal>
            <M.Content align="start" sideOffset={4} className="z-50 max-h-[70vh] w-(--radix-dropdown-menu-trigger-width) animate-pop overflow-y-auto rounded-lg border border-line-strong bg-raised p-1">
              {projects.map((p) => (
                <M.Item key={p.id} asChild>
                  <Link to={`/p/${p.id}`} onClick={onPick} className={item}>
                    <span className={`size-1.5 rounded-full ${p.id === project.id ? "bg-accent" : ""}`} />
                    <span className="min-w-0 flex-1 truncate">{p.name}</span>
                    <span className="text-xs text-faint tabular-nums">{p.endpoints}</span>
                  </Link>
                </M.Item>
              ))}
              <M.Separator className="my-1 h-px bg-line-strong" />
              <M.Item className={item} onSelect={() => open("new-project")}>
                <Plus size={14} /> New project
              </M.Item>
              <M.Item className={item} onSelect={() => open("settings")}>
                <Settings2 size={14} /> Project settings
              </M.Item>
              <M.Item asChild>
                <a href={api.exportUrl(project.id)} download className={item}>
                  <Download size={14} /> Export {project.name}
                </a>
              </M.Item>
              <M.Item className={item} onSelect={() => open("import")}>
                <Upload size={14} /> Import…
              </M.Item>
              <M.Item className={item} onSelect={() => open("agent")}>
                <Bot size={14} /> Connect an AI agent
              </M.Item>
              {!auth.data?.off && (
                <>
                  <M.Separator className="my-1 h-px bg-line-strong" />
                  {auth.data?.me?.admin && (
                    <M.Item className={item} onSelect={() => open("people")}>
                      <Users size={14} /> People
                    </M.Item>
                  )}
                  <M.Item className={item} onSelect={() => open("account")}>
                    <UserRound size={14} /> <span className="truncate">Your account ({auth.data?.me?.name})</span>
                  </M.Item>
                  <M.Item
                    className={item}
                    onSelect={async () => {
                      try {
                        await api.logout();
                        window.location.assign(import.meta.env.BASE_URL); // and drop what is loaded
                      } catch (e) {
                        toast.error((e as Error).message);
                      }
                    }}
                  >
                    <LogOut size={14} /> Log out
                  </M.Item>
                </>
              )}
              <M.Separator className="my-1 h-px bg-line-strong" />
              <M.Item className={`${item} text-danger`} onSelect={() => open("delete")}>
                <Trash2 size={14} /> Delete {project.name}
              </M.Item>
            </M.Content>
          </M.Portal>
        </M.Root>
      </div>

      <NavLink
        to={`/p/${project.id}/log`}
        onClick={onPick}
        className="mx-2 mb-2 flex h-8 items-center gap-2.5 rounded-md px-2.5 text-muted transition-colors hover:bg-panel hover:text-ink aria-[current=page]:bg-raised aria-[current=page]:text-ink pointer-coarse:h-11"
      >
        <ScrollText size={14} className="text-faint" /> Request log
      </NavLink>

      <div className="flex items-center gap-1 px-2 pb-2">
        <div className="relative flex-1">
          <Search size={14} className="absolute top-1/2 left-2.5 -translate-y-1/2 text-faint" />
          <input
            type="search"
            aria-label="Filter endpoints"
            placeholder="Filter"
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
            className="field h-8 border-transparent bg-panel pl-8 pointer-coarse:h-11"
          />
        </div>
        <IconButton label="New endpoint" onClick={() => open("new-endpoint")}>
          <Plus size={16} />
        </IconButton>
      </div>

      <nav aria-label="Endpoints" className="min-h-0 flex-1 overflow-y-auto px-2 pb-2">
        {shown?.map((e) => (
          <NavLink
            key={e.id}
            to={`/p/${project.id}/e/${e.id}`}
            onClick={onPick}
            title={`${e.method} ${e.path}`}
            className="flex h-8 items-center gap-2 rounded-md px-2 font-mono text-[13px] text-muted transition-colors hover:bg-panel hover:text-ink aria-[current=page]:bg-raised aria-[current=page]:text-ink pointer-coarse:h-11"
          >
            <span className="w-14 shrink-0 text-[11px] text-faint">{e.method}</span>
            <span className="truncate">{e.path}</span>
          </NavLink>
        ))}
        {error && <p className="px-2 py-1 text-danger">{error}</p>}
        {shown?.length === 0 && (
          <p className="px-2 py-1 text-faint">{endpoints!.length === 0 ? "No endpoints yet." : `Nothing matches “${filter.trim()}”.`}</p>
        )}
        <SocketList project={project} filter={q} onPick={onPick} /> {/* websocket: */}
      </nav>

      <button type="button" onClick={() => open("palette")} className="flex items-center justify-between border-t border-line px-4 py-2.5 text-faint transition-colors hover:text-ink">
        Jump to… <Kbd>{MOD}K</Kbd>
      </button>
    </div>
  );
}

function Palette({ project, projects, endpoints, open }: { project: Project; projects: Project[]; endpoints: Endpoint[]; open: (o: Open) => void }) {
  const navigate = useNavigate();
  const go = (to: string) => {
    open(null);
    navigate(to);
  };
  const item = "flex h-9 items-center gap-2 rounded-md px-2.5 data-[selected=true]:bg-line-strong pointer-coarse:h-11";
  const group = "[&_[cmdk-group-heading]]:px-2.5 [&_[cmdk-group-heading]]:py-1.5 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:text-faint";
  return (
    <D.Root open onOpenChange={(o) => !o && open(null)}>
      <D.Portal>
        <D.Overlay className="fixed inset-0 z-40 animate-fade bg-rail/75" />
        <D.Content aria-describedby={undefined} className="fixed inset-x-4 top-[14vh] z-50 mx-auto max-w-lg animate-pop overflow-hidden rounded-xl border border-line-strong bg-panel">
          <D.Title className="sr-only">Jump to</D.Title>
          <Command loop>
            <Command.Input autoFocus placeholder="Find an endpoint or project" className="h-12 w-full border-b border-line bg-transparent px-4 text-base outline-none" />
            <Command.List className="max-h-[50vh] overflow-y-auto p-1.5">
              <Command.Empty className="px-2.5 py-6 text-center text-muted">Nothing found.</Command.Empty>
              {endpoints.length > 0 && (
                <Command.Group heading={project.name} className={group}>
                  {endpoints.map((e) => (
                    <Command.Item key={e.id} value={`${e.method} ${e.path} ${e.id}`} onSelect={() => go(`/p/${project.id}/e/${e.id}`)} className={`${item} font-mono text-[13px]`}>
                      <span className="w-16 text-[11px] text-faint">{e.method}</span>
                      <span className="truncate">{e.path}</span>
                    </Command.Item>
                  ))}
                </Command.Group>
              )}
              {projects.length > 1 && (
                <Command.Group heading="Projects" className={group}>
                  {projects.filter((p) => p.id !== project.id).map((p) => (
                    <Command.Item key={p.id} value={`project ${p.name} ${p.id}`} onSelect={() => go(`/p/${p.id}`)} className={item}>
                      <span className="truncate">{p.name}</span>
                    </Command.Item>
                  ))}
                </Command.Group>
              )}
              <Command.Group heading="Actions" className={group}>
                <Command.Item onSelect={() => go(`/p/${project.id}/log`)} className={item}>
                  <ScrollText size={14} className="text-faint" /> Request log
                </Command.Item>
                <Command.Item onSelect={() => open("settings")} className={item}>
                  <Settings2 size={14} className="text-faint" /> Project settings
                </Command.Item>
                <Command.Item onSelect={() => open("new-endpoint")} className={item}>
                  <Plus size={14} className="text-faint" /> New endpoint
                </Command.Item>
                <Command.Item onSelect={() => open("new-project")} className={item}>
                  <Plus size={14} className="text-faint" /> New project
                </Command.Item>
                <Command.Item onSelect={() => open("import")} className={item}>
                  <Upload size={14} className="text-faint" /> Import OpenAPI or a Mocker file
                </Command.Item>
                <Command.Item onSelect={() => open("agent")} className={item}>
                  <Bot size={14} className="text-faint" /> Connect an AI agent
                </Command.Item>
              </Command.Group>
            </Command.List>
          </Command>
        </D.Content>
      </D.Portal>
    </D.Root>
  );
}

function Centered({ title, text, children }: { title: string; text: React.ReactNode; children: React.ReactNode }) {
  return (
    <div className="flex h-full flex-col justify-center px-6 pb-[12vh] sm:px-[12%]">
      <h1 className="text-2xl font-medium tracking-tight text-balance">{title}</h1>
      <div className="mt-2 max-w-[52ch] text-base text-pretty text-muted">{text}</div>
      <div className="mt-6">{children}</div>
    </div>
  );
}

export function Welcome() {
  const { open } = useShell();
  return (
    <Centered
      title="Mock a backend that isn't ready yet"
      text={
        <>
          A project groups the endpoints of one service. Name it, add endpoints, and call them at{" "}
          <span className="font-mono text-ink">{mockUrl("name", "/path")}</span>.
        </>
      }
    >
      <Button variant="primary" onClick={() => open("new-project")}>
        Create your first project
      </Button>
      <Button variant="ghost" className="ml-2" onClick={() => open("import")}>
        Import an OpenAPI file
      </Button>
      <Button variant="ghost" onClick={() => open("agent")}>
        Connect an AI agent
      </Button>
    </Centered>
  );
}

export function ProjectHome() {
  const { project, endpoints, open } = useShell();
  if (!project || !endpoints) return null;
  if (endpoints.length > 0) return <Navigate to={`/p/${project.id}/e/${endpoints[0].id}`} replace />;
  return (
    <Centered
      title={`${project.name} has no endpoints`}
      text={
        <>
          Add a method and path. It starts answering at <span className="font-mono text-ink">{mockUrl(project.name, "/…")}</span> as soon as you create it.
        </>
      }
    >
      <Button variant="primary" onClick={() => open("new-endpoint")}>
        <Plus size={16} /> New endpoint
      </Button>
    </Centered>
  );
}

export function Missing() {
  const { project } = useShell();
  return (
    <Centered title="This endpoint is gone" text="It may have been deleted in another tab.">
      <Link to={project ? `/p/${project.id}` : "/"} className="underline underline-offset-4">
        Back to the project
      </Link>
    </Centered>
  );
}
