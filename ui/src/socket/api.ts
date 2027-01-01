import { ApiError, SIGNED_OUT, type Condition, type Header, type MatchMode } from "../api";

export type Trigger = "message" | "connect" | "refuse";
export type Format = "json" | "text";
export type Message = { body: string; delayMs: number };
export type SocketEndpoint = { id: number; projectId: number; path: string };
export type RuleInput = {
  name: string;
  on: Trigger;
  conditions: Condition[];
  matchMode: MatchMode;
  matchBody: string;
  format: Format;
  template: boolean;
  messages: Message[];
  repeatMs: number;
  closeCode: number;
  closeReason: string;
  status: number;
  body: string;
};
export type Rule = RuleInput & { id: number; rev: string };
export type SocketDetail = SocketEndpoint & { rules: Rule[] };
export type Check = { ruleId: number; name: string; matched: boolean; reason: string };
export type Line = {
  id: number;
  time: string;
  incoming: boolean;
  body: string;
  truncated: boolean;
  binary: boolean;
  ruleId: number;
  rule: string;
  byHand: boolean;
  checks: Check[];
};
export type Connection = {
  id: number;
  endpointId: number;
  time: string;
  path: string;
  query: string;
  status: number;
  outcome: "connected" | "refused" | "origin_refused" | "too_many_connections" | "bad_handshake";
  open: boolean;
  ended: string | null;
  closeCode: number;
  closeReason: string;
  closedBy: "mocker" | "app" | "";
  messages: number;
  unanswered: number;
};
export type ConnectionDetail = Connection & { message: string; headers: Header[]; checks: Check[]; lines: Line[] };

/** What another kind of file would become. */
export type Converted = {
  kind: "asyncapi" | "recording";
  title: string;
  endpoints: { path: string; rules: RuleInput[]; unprompted: { name: string; body: string; format: Format }[] }[];
  notes: string[];
};

const base = "/_mocker/api/sockets";

async function call<T>(method: string, path: string, body?: unknown): Promise<T> {
  let res: Response;
  try {
    res = await fetch(base + path, {
      method,
      headers: method === "GET" ? undefined : { "Content-Type": "application/json" },
      body: body === undefined ? undefined : typeof body === "string" ? body : JSON.stringify(body),
    });
  } catch {
    throw new ApiError("Can't reach the Mocker server. Is it still running?", 0, {});
  }
  if (res.status === 401) window.dispatchEvent(new Event(SIGNED_OUT));
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => null);
  if (!res.ok || data === null) throw new ApiError(data?.message ?? `The server answered with ${res.status}.`, res.status, data?.fields ?? {});
  return data as T;
}

export const sockets = {
  endpoints: (projectId: number) => call<SocketEndpoint[]>("GET", `/projects/${projectId}/endpoints`),
  endpoint: (id: number) => call<SocketDetail>("GET", `/endpoints/${id}`),
  createEndpoint: (projectId: number, path: string) => call<SocketEndpoint>("POST", `/projects/${projectId}/endpoints`, { path }),
  updateEndpoint: (id: number, path: string) => call<SocketEndpoint>("PUT", `/endpoints/${id}`, { path }),
  deleteEndpoint: (id: number) => call<void>("DELETE", `/endpoints/${id}`),

  createRule: (endpointId: number, r: RuleInput) => call<Rule>("POST", `/endpoints/${endpointId}/rules`, r),
  /** Without rev it overwrites whatever is there. */
  updateRule: (id: number, r: RuleInput, rev?: string) => call<Rule>("PUT", `/rules/${id}`, { ...r, rev }),
  duplicateRule: (id: number) => call<Rule>("POST", `/rules/${id}/duplicate`),
  deleteRule: (id: number) => call<void>("DELETE", `/rules/${id}`),
  reorder: (endpointId: number, ids: number[]) => call<void>("PUT", `/endpoints/${endpointId}/rules/order`, { ids }),

  connections: (endpointId: number) => call<Connection[]>("GET", `/endpoints/${endpointId}/connections`),
  clearConnections: (endpointId: number) => call<void>("DELETE", `/endpoints/${endpointId}/connections`),
  connection: (id: number) => call<ConnectionDetail>("GET", `/connections/${id}`),
  reply: (connectionId: number, line: number) => call<Rule>("POST", `/connections/${connectionId}/reply`, { line }),
  /** Connection 0 sends to everyone who is connected. */
  send: (endpointId: number, m: { body: string; format: Format; template: boolean; connection: number }) =>
    call<{ sent: number }>("POST", `/endpoints/${endpointId}/send`, m),

  exportUrl: (projectId: number) => `${base}/projects/${projectId}/export`,
  convert: (projectId: number, file: string, side: string) => call<Converted>("POST", `/projects/${projectId}/convert?side=${side}`, file),
  importFile: (projectId: number, file: string) => call<{ endpoints: number }>("POST", `/projects/${projectId}/import`, file),
};

export const socketUrl = (project: string, path: string) => `${window.location.origin.replace(/^http/, "ws")}/${project}${path}`;
