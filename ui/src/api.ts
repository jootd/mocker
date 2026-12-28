export type MatchMode = "any" | "exact" | "contains" | "schema";
export type Condition = {
  source: "query" | "header" | "path" | "body";
  name: string;
  op: "equals" | "contains" | "regex" | "present" | "absent";
  value: string;
};
export type Header = { name: string; value: string };
export type Project = { id: number; name: string; cors: boolean; endpoints: number };
export type Endpoint = { id: number; projectId: number; method: string; path: string };
export type ResponseInput = {
  name: string;
  conditions: Condition[];
  matchMode: MatchMode;
  matchBody: string;
  status: number;
  contentType: string;
  headers: Header[];
  body: string;
  template: boolean;
  delayMs: number;
};
export type MockResponse = ResponseInput & { id: number; rev: string };
export type EndpointDetail = Endpoint & { responses: MockResponse[] };
export type LogSummary = {
  id: number;
  time: string;
  projectId: number;
  endpointId: number;
  method: string;
  path: string;
  mockPath: string;
  query: string;
  status: number;
  outcome: "matched" | "cors_preflight" | "project_not_found" | "endpoint_not_found" | "no_response_matched" | "body_too_large" | "unreadable_body";
  response: string;
};
export type LogEntry = LogSummary & {
  message: string;
  headers: Header[];
  body: string;
  truncated: boolean;
  binary: boolean;
  preflight: boolean;
  matchable: boolean;
  checks: { responseId: number; name: string; mode: MatchMode; conditions: number; matched: boolean; reason: string }[] | null;
};
export type Fields = Record<string, string>;

export class ApiError extends Error {
  constructor(message: string, readonly status: number, readonly fields: Fields) {
    super(message);
  }
}

export type AuthStatus = { state: "setup" | "login" | "ready"; off: boolean; managed: boolean; me: Person | null };
export type Person = { id: number; name: string; admin: boolean; created: number };
export type Invite = { id: number; admin: boolean; created: number; expires: number };
export type Token = { id: number; name: string; created: number; lastUsed: number };

/** Sent on window when the server no longer knows this session. */
export const SIGNED_OUT = "mocker:signed-out";

async function call<T>(method: string, path: string, body?: unknown, raw = false): Promise<T> {
  let res: Response;
  try {
    res = await fetch(`/_mocker/api${path}`, {
      method,
      headers: method === "GET" ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : raw ? (body as string) : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("Can't reach the Mocker server. Is it still running?", 0, {});
  }
  if (res.status === 401) window.dispatchEvent(new Event(SIGNED_OUT));
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => null);
  if (!res.ok || data === null) {
    throw new ApiError(data?.message ?? `The server answered with ${res.status}.`, res.status, data?.fields ?? {});
  }
  return data as T;
}

export const api = {
  authStatus: () => call<AuthStatus>("GET", "/auth/status"),
  setup: (code: string, name: string, password: string) => call<void>("POST", "/auth/setup", { code, name, password }),
  login: (name: string, password: string) => call<void>("POST", "/auth/login", { name, password }),
  logout: () => call<void>("POST", "/auth/logout", {}),
  changePassword: (current: string, password: string) => call<void>("PUT", "/auth/password", { current, password }),
  checkInvite: (code: string) => call<{ reset: boolean; name: string }>("POST", "/auth/invite/check", { code }),
  acceptInvite: (code: string, name: string, password: string) => call<void>("POST", "/auth/invite/accept", { code, name, password }),
  changeName: (name: string) => call<void>("PUT", "/auth/name", { name }),
  people: () => call<{ people: Person[]; invites: Invite[] }>("GET", "/auth/people"),
  setAdmin: (id: number, admin: boolean) => call<void>("PUT", `/auth/people/${id}`, { admin }),
  removePerson: (id: number) => call<void>("DELETE", `/auth/people/${id}`),
  resetPerson: (id: number) => call<{ code: string }>("POST", `/auth/people/${id}/reset`),
  createInvite: (admin: boolean) => call<{ code: string }>("POST", "/auth/invites", { admin }),
  deleteInvite: (id: number) => call<void>("DELETE", `/auth/invites/${id}`),
  tokens: () => call<Token[]>("GET", "/auth/tokens"),
  createToken: (name: string) => call<Token & { secret: string }>("POST", "/auth/tokens", { name }),
  deleteToken: (id: number) => call<void>("DELETE", `/auth/tokens/${id}`),

  projects: () => call<Project[]>("GET", "/projects"),
  createProject: (p: { name: string; cors: boolean }) => call<Project>("POST", "/projects", p),
  updateProject: (id: number, p: { name: string; cors: boolean }) => call<Project>("PUT", `/projects/${id}`, p),
  deleteProject: (id: number) => call<void>("DELETE", `/projects/${id}`),

  endpoints: (projectId: number) => call<Endpoint[]>("GET", `/projects/${projectId}/endpoints`),
  endpoint: (id: number) => call<EndpointDetail>("GET", `/endpoints/${id}`),
  createEndpoint: (projectId: number, e: { method: string; path: string }) =>
    call<Endpoint>("POST", `/projects/${projectId}/endpoints`, e),
  updateEndpoint: (id: number, e: { method: string; path: string }) => call<Endpoint>("PUT", `/endpoints/${id}`, e),
  deleteEndpoint: (id: number) => call<void>("DELETE", `/endpoints/${id}`),

  createResponse: (endpointId: number, r: ResponseInput) =>
    call<MockResponse>("POST", `/endpoints/${endpointId}/responses`, r),
  /** rev is the version the edit started from; leave it out to overwrite whatever is there. */
  updateResponse: (id: number, r: ResponseInput, rev?: string) => call<MockResponse>("PUT", `/responses/${id}`, { ...r, rev }),
  duplicateResponse: (id: number) => call<MockResponse>("POST", `/responses/${id}/duplicate`),
  deleteResponse: (id: number) => call<void>("DELETE", `/responses/${id}`),
  reorder: (endpointId: number, ids: number[]) => call<void>("PUT", `/endpoints/${endpointId}/responses/order`, { ids }),

  exportUrl: (projectId: number) => `/_mocker/api/projects/${projectId}/export`,
  importFile: (file: string, existing?: "replace" | "copy") =>
    call<{ projects: Project[]; notes: string[] }>("POST", `/import${existing ? `?existing=${existing}` : ""}`, file, true),

  log: (projectId: number) => call<LogSummary[]>("GET", `/projects/${projectId}/log`),
  logEntry: (id: number) => call<LogEntry>("GET", `/log/${id}`),
  clearLog: (projectId: number) => call<void>("DELETE", `/projects/${projectId}/log`),
  mockFromLog: (id: number, path = "") => call<{ endpointId: number; responseId: number }>("POST", `/log/${id}/mock`, { path }),
};
