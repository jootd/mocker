import type { Condition, MatchMode, ResponseInput } from "./api";

export const METHODS = ["GET", "POST", "PUT", "PATCH", "DELETE", "HEAD", "OPTIONS"];

export const RULES: { mode: MatchMode; label: string; short: string; help: string }[] = [
  { mode: "any", label: "Any body", short: "Any request", help: "With or without a body." },
  { mode: "contains", label: "Contains", short: "Contains fields", help: "The JSON body includes these fields. Anything extra is ignored." },
  { mode: "exact", label: "Exact", short: "Exact body", help: "The body equals this. Key order in JSON doesn't matter." },
  { mode: "schema", label: "JSON Schema", short: "JSON Schema", help: "The JSON body validates against this schema." },
];

export const ruleOf = (mode: MatchMode) => RULES.find((r) => r.mode === mode)!;

/** One line for lists: what a response reacts to. */
export function ruleLabel(mode: MatchMode, conditions: number) {
  if (conditions === 0) return ruleOf(mode).short;
  const n = plural(conditions, "condition");
  return mode === "any" ? n : `${ruleOf(mode).short} and ${n}`;
}

export const catchesAll = (r: Pick<ResponseInput, "matchMode" | "conditions">) => r.matchMode === "any" && r.conditions.length === 0;

export const pathParams = (path: string) => path.split("/").filter((s) => /^\{.+\}$/.test(s)).map((s) => s.slice(1, -1));

export const STATUS: Record<number, string> = {
  200: "OK", 201: "Created", 202: "Accepted", 203: "Non-Authoritative Information", 204: "No Content", 205: "Reset Content", 206: "Partial Content", 207: "Multi-Status",
  300: "Multiple Choices", 301: "Moved Permanently", 302: "Found", 303: "See Other", 304: "Not Modified", 307: "Temporary Redirect", 308: "Permanent Redirect",
  400: "Bad Request", 401: "Unauthorized", 402: "Payment Required", 403: "Forbidden", 404: "Not Found", 405: "Method Not Allowed", 406: "Not Acceptable",
  408: "Request Timeout", 409: "Conflict", 410: "Gone", 411: "Length Required", 412: "Precondition Failed", 413: "Content Too Large", 414: "URI Too Long",
  415: "Unsupported Media Type", 416: "Range Not Satisfiable", 418: "I'm a teapot", 422: "Unprocessable Content", 423: "Locked", 424: "Failed Dependency",
  425: "Too Early", 426: "Upgrade Required", 428: "Precondition Required", 429: "Too Many Requests", 431: "Request Header Fields Too Large", 451: "Unavailable For Legal Reasons",
  500: "Internal Server Error", 501: "Not Implemented", 502: "Bad Gateway", 503: "Service Unavailable", 504: "Gateway Timeout", 507: "Insufficient Storage", 511: "Network Authentication Required",
};

export type OptionGroup = { heading: string; options: { value: string; text?: string }[] };

const statusGroup = (heading: string, first: string): OptionGroup => ({
  heading,
  options: Object.entries(STATUS).filter(([code]) => code[0] === first).map(([value, text]) => ({ value, text })),
});
export const STATUS_GROUPS = [
  statusGroup("Success", "2"),
  statusGroup("Redirect", "3"),
  statusGroup("Client error", "4"),
  statusGroup("Server error", "5"),
];

const types = (heading: string, ...values: string[]): OptionGroup => ({ heading, options: values.map((value) => ({ value })) });
export const CONTENT_TYPE_GROUPS = [
  types("JSON", "application/json", "application/problem+json", "application/vnd.api+json", "application/ld+json", "application/x-ndjson"),
  types("Text", "text/plain", "text/html", "text/csv", "text/css", "text/javascript", "text/markdown", "text/event-stream"),
  types("XML", "application/xml", "text/xml", "application/soap+xml", "image/svg+xml"),
  types("Other", "application/x-www-form-urlencoded", "application/yaml", "application/graphql-response+json", "application/octet-stream"),
];

/** Mirrors the server: x-ndjson and the like are not one JSON document. */
export const isJsonType = (type: string) => /[/+]json$/i.test(type.split(";")[0].trim());

export type Language = "json" | "ndjson" | "html" | "xml" | "css" | "javascript" | "yaml" | "text";
export const LANGUAGES: Record<Language, string> = {
  json: "JSON", ndjson: "JSON lines", html: "HTML", xml: "XML", css: "CSS", javascript: "JavaScript", yaml: "YAML", text: "Plain text",
};
export function languageOf(type: string): Language {
  const t = type.split(";")[0].trim().toLowerCase();
  if (isJsonType(t)) return "json";
  if (/[/-]ndjson$|\/jsonl$/.test(t)) return "ndjson";
  if (/\/(xhtml\+xml|html)$/.test(t)) return "html";
  if (/[/+]xml$/.test(t)) return "xml";
  if (/\/css$/.test(t)) return "css";
  if (/\/(x-)?(java|ecma)script$/.test(t)) return "javascript";
  if (/[/+](x-)?yaml$/.test(t)) return "yaml";
  return "text";
}

export const isMac = /Mac|iPhone|iPad/.test(navigator.userAgent);
export const MOD = isMac ? "⌘" : "Ctrl ";

export const mockUrl = (project: string, path: string) => `${window.location.origin}/${project}${path}`;

const quote = (s: string) => `'${s.replaceAll("'", `'\\''`)}'`;

/** A body that satisfies the rule, as far as one can be made up. */
function sampleBody(r: Pick<ResponseInput, "matchMode" | "matchBody"> | undefined, fields: Condition[]): [string, string] {
  const saved = r && (r.matchMode === "exact" || r.matchMode === "contains") ? r.matchBody.trim() && r.matchBody : "";
  let parsed: unknown;
  try {
    parsed = saved ? JSON.parse(saved) : undefined;
  } catch {
    return [saved, "text/plain"];
  }
  // Left as written where possible: re-serialising would round large numbers.
  if (fields.length === 0 || r?.matchMode === "exact") return [saved, "application/json"];
  let root = parsed;
  for (const f of fields) root = put(root, f.name.split("."), /^(true|false|null|-?(0|[1-9]\d{0,14})(\.\d+)?)$/.test(f.value) ? JSON.parse(f.value) : f.value);
  return [JSON.stringify(root), "application/json"];
}

/** Sets a nested value, making objects and lists on the way. */
function put(node: unknown, [key, ...rest]: string[], value: unknown): unknown {
  if (key === undefined) return value;
  if (Array.isArray(node) || (node === undefined && /^\d+$/.test(key))) {
    const list = [...((node as unknown[]) ?? [])];
    const i = Math.min(Number(key) || 0, 50);
    while (list.length < i) list.push(null);
    list[i] = put(list[i] ?? undefined, rest, value);
    return list;
  }
  const o = (node && typeof node === "object" ? node : {}) as Record<string, unknown>;
  return { ...o, [key]: put(o[key], rest, value) };
}

export function curlFor(url: string, method: string, r?: Pick<ResponseInput, "matchMode" | "matchBody" | "conditions">) {
  // Values that satisfy the conditions. A regex can't be turned into one.
  const known = (r?.conditions ?? []).filter((c) => c.op !== "absent" && c.op !== "regex").map((c) => ({ ...c, value: c.op === "present" ? "1" : c.value }));
  // curl would expand {id}, and a real call needs a value there anyway.
  let target = url.replace(/\{([^/}]+)\}/g, (_, name) => encodeURIComponent(known.find((c) => c.source === "path" && c.name === name)?.value || "1"));
  const query = known.filter((c) => c.source === "query").map((c) => `${encodeURIComponent(c.name)}=${encodeURIComponent(c.value)}`);
  if (query.length) target += `?${query.join("&")}`;

  const parts = ["curl", quote(target)];
  for (const c of known) if (c.source === "header") parts.push("-H", quote(`${c.name}: ${c.value}`));
  if (method === "HEAD") parts.push("--head");
  else if (method !== "GET") parts.push("-X", method);
  const [body, type] = sampleBody(r, known.filter((c) => c.source === "body"));
  if (body) {
    if (method === "GET") parts.push("-X", "GET"); // or curl would send a POST
    parts.push("-H", quote(`Content-Type: ${type}`), "--data-binary", quote(body));
  }
  return parts.join(" ");
}

const PLACEHOLDER = /\{\{[^{}\n]*\}\}/g;

/** Swaps placeholders for a 0 of the same length, so the rest can be parsed and error positions hold. */
export const maskPlaceholders = (text: string) => text.replace(PLACEHOLDER, (m) => "0".padEnd(m.length));

/** Re-indents JSON without parsing values, so large numbers and placeholders survive. Null if invalid. */
export function formatJson(source: string, template = false): string | null {
  // Placeholders travel as numbers, which are fine both as a value and in a string.
  const held: string[] = [];
  let mark = "90071";
  while (source.includes(mark)) mark += "7";
  const text = template ? source.replace(PLACEHOLDER, (m) => `${mark}${String(held.push(m) - 1).padStart(6, "0")}`) : source;
  try {
    JSON.parse(text);
  } catch {
    return null;
  }
  const tokens = text.match(/"(?:\\.|[^"\\])*"|[{}[\],:]|[^\s{}[\],:"]+/g) ?? [];
  let out = "";
  let depth = 0;
  const newline = () => "\n" + "  ".repeat(depth);
  tokens.forEach((t, i) => {
    const prev = tokens[i - 1];
    const next = tokens[i + 1];
    if (t === "{" || t === "[") {
      out += t;
      if (next !== "}" && next !== "]") {
        depth++;
        out += newline();
      }
    } else if (t === "}" || t === "]") {
      if (prev !== "{" && prev !== "[") {
        depth--;
        out += newline();
      }
      out += t;
    } else if (t === ",") out += "," + newline();
    else if (t === ":") out += ": ";
    else out += t;
  });
  return held.length ? out.replace(new RegExp(`${mark}(\\d{6})`, "g"), (_, i) => held[Number(i)]) : out;
}

/** Turns segments that look like ids into params: /users/42 becomes /users/{id}. */
export function generalise(path: string) {
  let n = 0;
  return path
    .split("/")
    .map((s) => (/^\d+$|^[0-9a-f]{8}(-[0-9a-f]{4}){3}-[0-9a-f]{12}$|^(?=.*\d)[0-9a-f]{16,}$/i.test(s) ? (++n === 1 ? "{id}" : `{id${n}}`) : s))
    .join("/");
}

export const plural = (n: number, word: string) => `${n} ${word}${n === 1 ? "" : "s"}`;
