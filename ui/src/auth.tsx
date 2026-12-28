import { useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound, Trash2 } from "lucide-react";
import { Dialog as D } from "radix-ui";
import { useEffect, useState, type FormEvent, type ReactNode } from "react";
import { toast } from "sonner";
import { api, SIGNED_OUT, type ApiError, type Fields, type Person, type Token } from "./api";
import { CopyButton } from "./endpoint";
import { Button, Confirm, Dialog, Field, IconButton } from "./ui";

const STATUS = ["auth"];
export const useAuth = () => useQuery({ queryKey: STATUS, queryFn: api.authStatus, staleTime: Infinity });

/** Links carry their code after the #, where it never reaches a server log. */
const fromLink = (kind: string) => new RegExp(`[#&]${kind}=([a-z0-9]+)`, "i").exec(window.location.hash)?.[1] ?? "";
const setupCode = fromLink("setup");
const inviteCode = fromLink("invite");
if (setupCode || inviteCode) window.history.replaceState(null, "", window.location.pathname + window.location.search);

/** Shows the login over the app when a session ends, so unsaved edits survive it. */
export function Gate({ children }: { children: ReactNode }) {
  const auth = useAuth();
  const client = useQueryClient();
  const [entered, setEntered] = useState(false);
  const [invite, setInvite] = useState(inviteCode);
  const state = auth.data?.state;

  useEffect(() => {
    const check = () => void client.invalidateQueries({ queryKey: STATUS });
    window.addEventListener(SIGNED_OUT, check);
    return () => window.removeEventListener(SIGNED_OUT, check);
  }, [client]);
  useEffect(() => {
    if (state === "ready") setEntered(true);
  }, [state]);
  useEffect(() => {
    // Pasting a link into this tab only changes the hash, which loads nothing.
    const onHash = () => (fromLink("invite") || fromLink("setup")) && window.location.reload();
    window.addEventListener("hashchange", onHash);
    return () => window.removeEventListener("hashchange", onHash);
  }, []);

  if (auth.isError && !auth.data) {
    return (
      <Screen title="Mocker isn't answering" text={auth.error.message}>
        <Button variant="primary" onClick={() => auth.refetch()}>
          Try again
        </Button>
      </Screen>
    );
  }
  if (!state) return null;
  const done = () => client.invalidateQueries();
  if (invite && state !== "setup") {
    const close = () => {
      setInvite("");
      return done();
    };
    return <Invited code={invite} onDone={close} />;
  }
  return (
    <>
      {(state === "ready" || entered) && (
        <div className="h-full" inert={state !== "ready"}>
          {children}
        </div>
      )}
      {state === "login" && <Login onDone={done} />}
      {state === "setup" && <Setup onDone={done} />}
    </>
  );
}

function Screen({ title, text, children }: { title: string; text: ReactNode; children: ReactNode }) {
  // A modal, so that it takes over from any dialog that is already open.
  return (
    <D.Root open>
      <D.Portal>
        <D.Content className="fixed inset-0 z-[60] overflow-y-auto bg-canvas outline-none">
          <div className="flex min-h-full flex-col justify-center px-6 py-10 sm:px-[12%]">
            <img src={`${import.meta.env.BASE_URL}icon.svg`} alt="" className="mb-5 size-9" />
            <D.Title className="text-2xl font-medium tracking-tight text-balance">{title}</D.Title>
            <D.Description className="mt-2 max-w-[52ch] text-base text-pretty text-muted">{text}</D.Description>
            <div className="mt-6 max-w-sm">{children}</div>
          </div>
        </D.Content>
      </D.Portal>
    </D.Root>
  );
}

function useForm(run: () => Promise<unknown>) {
  const [busy, setBusy] = useState(false);
  const [errors, setErrors] = useState<Fields>({});
  const submit = async (e: FormEvent) => {
    e.preventDefault();
    setBusy(true);
    setErrors({});
    try {
      await run();
    } catch (err) {
      const { fields, message } = err as ApiError;
      if (fields && Object.keys(fields).length) setErrors(fields);
      else toast.error(message);
    } finally {
      setBusy(false);
    }
  };
  return { busy, errors, submit };
}

function Password({ id, label, value, onChange, error, hint, isNew = false, autoFocus }: { id: string; label: string; value: string; onChange: (v: string) => void; error?: string; hint?: string; isNew?: boolean; autoFocus?: boolean }) {
  return (
    <Field id={id} label={label} error={error} hint={hint}>
      <input
        id={id}
        type="password"
        className="field"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoComplete={isNew ? "new-password" : "current-password"}
        autoFocus={autoFocus}
        aria-invalid={!!error}
        aria-describedby={`${id}-msg`}
      />
    </Field>
  );
}

function Name({ value, onChange, error, hint, autoFocus }: { value: string; onChange: (v: string) => void; error?: string; hint?: string; autoFocus?: boolean }) {
  return (
    <Field id="name" label="Name" error={error} hint={hint}>
      <input
        id="name"
        className="field"
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoComplete="username"
        autoCapitalize="off"
        spellCheck={false}
        autoFocus={autoFocus}
        aria-invalid={!!error}
        aria-describedby="name-msg"
      />
    </Field>
  );
}

function Login({ onDone }: { onDone: () => Promise<void> }) {
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const { busy, errors, submit } = useForm(async () => {
    await api.login(name, password);
    await onDone();
  });
  return (
    <Screen title="Log in to Mocker" text="Mocks keep answering without a login. This is only for changing them.">
      <form onSubmit={submit} noValidate className="space-y-5">
        <Name value={name} onChange={setName} autoFocus />
        <Password id="password" label="Password" value={password} onChange={setPassword} error={errors.password} />
        <Button variant="primary" type="submit" disabled={busy}>
          Log in
        </Button>
      </form>
      <p className="mt-8 text-xs text-pretty text-faint">
        Forgot your password? Ask an admin for a reset link, or run <span className="font-mono">mocker reset-password</span> on the computer Mocker runs on.
      </p>
    </Screen>
  );
}

function Setup({ onDone }: { onDone: () => Promise<void> }) {
  const [code, setCode] = useState(setupCode);
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const { busy, errors, submit } = useForm(async () => {
    await api.setup(code, name, password);
    await onDone();
  });
  return (
    <Screen title="Create your account" text="You'll be the admin. If you work in a team, you can invite the others next.">
      <form onSubmit={submit} noValidate className="space-y-5">
        {(!setupCode || errors.code) && (
          <Field id="code" label="Setup code" error={errors.code} hint="In the terminal where Mocker runs, or in docker logs: the part after #setup=">
            <input
              id="code"
              className="field font-mono"
              value={code}
              onChange={(e) => setCode(e.target.value)}
              autoComplete="off"
              autoCapitalize="off"
              spellCheck={false}
              autoFocus
              aria-invalid={!!errors.code}
              aria-describedby="code-msg"
            />
          </Field>
        )}
        <Name value={name} onChange={setName} error={errors.name} autoFocus={!!setupCode} />
        <Password id="password" label="Password" value={password} onChange={setPassword} error={errors.password} hint="At least 8 characters." isNew />
        <Button variant="primary" type="submit" disabled={busy}>
          Start using Mocker
        </Button>
      </form>
    </Screen>
  );
}

function Invited({ code, onDone }: { code: string; onDone: () => Promise<void> }) {
  const invite = useQuery({ queryKey: ["invite", code], queryFn: () => api.checkInvite(code), staleTime: Infinity });
  const [name, setName] = useState("");
  const [password, setPassword] = useState("");
  const { busy, errors, submit } = useForm(async () => {
    await api.acceptInvite(code, name, password);
    await onDone();
  });
  if (invite.isPending) return null;
  if (invite.isError) {
    return (
      <Screen title="This link doesn't work" text={invite.error.message}>
        <Button onClick={onDone}>Continue to Mocker</Button>
      </Screen>
    );
  }
  const { reset } = invite.data;
  return (
    <Screen
      title={reset ? `New password for ${invite.data.name}` : "Join this Mocker"}
      text={reset ? "You'll be logged out in other browsers." : "Create your account to see and edit the team's mocks."}
    >
      <form onSubmit={submit} noValidate className="space-y-5">
        {!reset && <Name value={name} onChange={setName} error={errors.name} hint="How your team will see you." autoFocus />}
        <Password id="password" label="Password" value={password} onChange={setPassword} error={errors.password} hint="At least 8 characters." isNew autoFocus={reset} />
        <Button variant="primary" type="submit" disabled={busy}>
          {reset ? "Save password" : "Create account"}
        </Button>
      </form>
    </Screen>
  );
}

const day = (unix: number) => new Date(unix * 1000).toLocaleDateString(undefined, { day: "numeric", month: "short", year: "numeric" });

function Secret({ value, copy }: { value: string; copy: string }) {
  return (
    <div className="flex items-start gap-2">
      <code className="min-w-0 flex-1 rounded-md border border-line bg-canvas px-3 py-2 font-mono text-[13px] break-all">{value}</code>
      <CopyButton text={value}>{copy}</CopyButton>
    </div>
  );
}

export function AccountDialog({ onClose }: { onClose: () => void }) {
  const auth = useAuth();
  const client = useQueryClient();
  const tokens = useQuery({ queryKey: ["tokens"], queryFn: api.tokens });
  const [tokenName, setTokenName] = useState("");
  const [created, setCreated] = useState<Token & { secret: string }>();
  const [revoking, setRevoking] = useState<Token>();
  const [name, setMyName] = useState(auth.data?.me?.name ?? "");
  const [current, setCurrent] = useState("");
  const [next, setNext] = useState("");

  const token = useForm(async () => {
    setCreated(await api.createToken(tokenName));
    setTokenName("");
    await client.invalidateQueries({ queryKey: ["tokens"] });
  });
  const rename = useForm(async () => {
    await api.changeName(name);
    await client.invalidateQueries({ queryKey: STATUS });
    toast.success("Name changed. Use it at your next login.");
  });
  const password = useForm(async () => {
    await api.changePassword(current, next);
    setCurrent("");
    setNext("");
    toast.success("Password changed. Other browsers are logged out.");
  });

  if (revoking) {
    return (
      <Confirm
        title={`Revoke ${revoking.name}?`}
        description="Agents and scripts that use this token stop working right away."
        action="Revoke token"
        onClose={() => setRevoking(undefined)}
        onConfirm={async () => {
          try {
            await api.deleteToken(revoking.id);
            if (created?.id === revoking.id) setCreated(undefined);
            setRevoking(undefined);
            await client.invalidateQueries({ queryKey: ["tokens"] });
          } catch (e) {
            toast.error((e as Error).message);
          }
        }}
      />
    );
  }
  return (
    <Dialog title="Your account" onClose={onClose}>
      <h3 className="text-muted">Access tokens</h3>
      <p className="mt-1 text-xs text-pretty text-faint">For your AI agents and scripts. A token can change every mock, but not accounts or other tokens.</p>
      <ul className="mt-3">
        {tokens.data?.map((t) => (
          <li key={t.id} className="flex items-center gap-3 border-t border-line py-1.5">
            <span className="min-w-0 flex-1 truncate">{t.name}</span>
            <span className="text-xs text-faint">{t.lastUsed ? `Used ${day(t.lastUsed)}` : "Never used"}</span>
            <IconButton label={`Revoke ${t.name}`} onClick={() => setRevoking(t)}>
              <Trash2 size={14} />
            </IconButton>
          </li>
        ))}
      </ul>
      {tokens.data?.length === 0 && <p className="text-faint">No tokens yet.</p>}
      {tokens.error && <p className="text-danger">{tokens.error.message}</p>}
      {created && (
        <div className="mt-3">
          <p className="mb-1.5 text-xs text-muted">Copy {created.name} now. It won't be shown again.</p>
          <Secret value={created.secret} copy="token" />
        </div>
      )}
      <form onSubmit={token.submit} noValidate className="mt-3 flex items-end gap-2">
        <div className="flex-1">
          <Field id="token-name" label="New token" error={token.errors.name}>
            <input id="token-name" className="field" value={tokenName} onChange={(e) => setTokenName(e.target.value)} placeholder="CI" autoComplete="off" aria-describedby="token-name-msg" />
          </Field>
        </div>
        <Button type="submit" disabled={token.busy || !tokenName.trim()} className="h-9">
          Create
        </Button>
      </form>

      <h3 className="mt-8 mb-3 text-muted">Name and password</h3>
      {auth.data?.managed ? (
        <p className="text-xs text-pretty text-faint">
          Set by <span className="font-mono">MOCKER_PASSWORD</span>. Change it there and restart Mocker.
        </p>
      ) : (
        <>
        <form onSubmit={rename.submit} noValidate className="mb-5 flex items-end gap-2">
          <div className="flex-1">
            <Name value={name} onChange={setMyName} error={rename.errors.name} />
          </div>
          <Button type="submit" disabled={rename.busy || !name.trim() || name.trim() === auth.data?.me?.name} className="h-9">
            Rename
          </Button>
        </form>
        <form onSubmit={password.submit} noValidate className="space-y-4">
          <Password id="current" label="Current password" value={current} onChange={setCurrent} error={password.errors.current} />
          <Password id="next" label="New password" value={next} onChange={setNext} error={password.errors.password} hint="At least 8 characters." isNew />
          <Button type="submit" disabled={password.busy || !current || !next}>
            Change password
          </Button>
        </form>
        </>
      )}
    </Dialog>
  );
}

export function PeopleDialog({ onClose }: { onClose: () => void }) {
  const auth = useAuth();
  const client = useQueryClient();
  const team = useQuery({ queryKey: ["people"], queryFn: api.people });
  const [link, setLink] = useState<{ text: string; url: string }>();
  const [asAdmin, setAsAdmin] = useState(false);
  const [removing, setRemoving] = useState<Person>();
  const [busy, setBusy] = useState(false);

  const run = async (change: () => Promise<unknown>) => {
    setBusy(true);
    try {
      await change();
      await client.invalidateQueries({ queryKey: ["people"] });
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };
  const show = (text: string, code: string) => setLink({ text, url: `${window.location.origin}/_mocker/#invite=${code}` });

  if (removing) {
    return (
      <Confirm
        title={`Remove ${removing.name}?`}
        description="They are logged out and their access tokens stop working right away. The mocks they made stay."
        action="Remove"
        onClose={() => setRemoving(undefined)}
        onConfirm={async () => {
          await run(() => api.removePerson(removing.id));
          setRemoving(undefined);
        }}
      />
    );
  }
  return (
    <Dialog title="People" description="Everyone here can edit all projects. Admins can also manage people." onClose={onClose}>
      <ul>
        {team.data?.people.map((p) => (
          <li key={p.id} className="flex items-center gap-1 border-t border-line py-1.5">
            <span className="min-w-0 flex-1 truncate">{p.name}</span>
            {p.id === auth.data?.me?.id ? (
              <span className="px-2 text-xs text-faint">You, admin</span>
            ) : (
              <>
                <select
                  aria-label={`Role of ${p.name}`}
                  className="field h-8 w-28 px-2 pointer-coarse:h-11"
                  value={p.admin ? "admin" : "member"}
                  disabled={busy}
                  onChange={(e) => run(() => api.setAdmin(p.id, e.target.value === "admin"))}
                >
                  <option value="member">Member</option>
                  <option value="admin">Admin</option>
                </select>
                <IconButton label={`New password link for ${p.name}`} disabled={busy} onClick={() => run(async () => show(`Send this to ${p.name}. It lets them choose a new password, once, within 7 days.`, (await api.resetPerson(p.id)).code))}>
                  <KeyRound size={14} />
                </IconButton>
                <IconButton label={`Remove ${p.name}`} onClick={() => setRemoving(p)}>
                  <Trash2 size={14} />
                </IconButton>
              </>
            )}
          </li>
        ))}
        {team.data?.invites.map((i) => (
          <li key={`i${i.id}`} className="flex items-center gap-1 border-t border-line py-1.5 text-muted">
            <span className="flex-1">Invited{i.admin && " as admin"}</span>
            <span className="px-2 text-xs text-faint">Until {day(i.expires)}</span>
            <IconButton label="Cancel this invite" disabled={busy} onClick={() => run(() => api.deleteInvite(i.id))}>
              <Trash2 size={14} />
            </IconButton>
          </li>
        ))}
      </ul>
      {team.error && <p className="text-danger">{team.error.message}</p>}
      <div className="mt-5 flex items-center gap-2">
        <Button
          variant="primary"
          disabled={busy}
          onClick={() => run(async () => show("Send this to one person. It works once, within 7 days.", (await api.createInvite(asAdmin)).code))}
        >
          Create invite link
        </Button>
        <label className="flex cursor-pointer items-center gap-2 px-2 text-muted">
          <input type="checkbox" className="accent-accent" checked={asAdmin} onChange={(e) => setAsAdmin(e.target.checked)} />
          as admin
        </label>
      </div>
      {link && (
        <div className="mt-4">
          <p className="mb-1.5 text-xs text-pretty text-muted">{link.text} It won't be shown again.</p>
          <Secret value={link.url} copy="link" />
          {/^(localhost|127\.|\[::1\])/.test(window.location.hostname) && (
            <p className="mt-1.5 text-xs text-pretty text-faint">
              This link only works on this computer. For others, start Mocker with <span className="font-mono">--addr :8080</span> and open it by this computer's name or address.
            </p>
          )}
        </div>
      )}
    </Dialog>
  );
}
