import { Plus, X } from "lucide-react";
import type { Condition } from "./api";
import { pathParams } from "./lib";
import { Button, IconButton, Message } from "./ui";

const SOURCES: Record<Condition["source"], string> = { query: "Query", header: "Header", path: "Path value", body: "Body field" };
const EXAMPLES = { query: "page", header: "Authorization", body: "user.email" };
const OPS: Record<Condition["op"], string> = {
  equals: "equals",
  contains: "contains",
  regex: "matches regex",
  present: "is present",
  absent: "is absent",
};
const needsValue = (op: Condition["op"]) => op !== "present" && op !== "absent";

export function Conditions({ value, onChange, path, error }: { value: Condition[]; onChange: (c: Condition[]) => void; path: string; error?: string }) {
  const params = pathParams(path);
  const mono = "field font-mono text-[13px]";
  return (
    <div>
      <div className="mb-1.5 flex items-center justify-between">
        <h4 className="text-muted">Conditions</h4>
        <Button variant="ghost" className="-mr-2 px-2" onClick={() => onChange([...value, { source: "query", name: "", op: "equals", value: "" }])}>
          <Plus size={14} /> Add condition
        </Button>
      </div>
      <ul className="space-y-2 max-sm:space-y-4">
        {value.map((c, i) => {
          const n = `Condition ${i + 1}`;
          const edit = (patch: Partial<Condition>) => onChange(value.map((x, j) => (j === i ? { ...x, ...patch } : x)));
          return (
            <li key={i} className="grid items-center grid-cols-[1fr_1fr_auto] gap-2 sm:grid-cols-[7.5rem_minmax(0,1fr)_9rem_minmax(0,1fr)_auto]">
              <select
                aria-label={`${n} source`}
                className="field px-2"
                value={c.source}
                onChange={(e) => {
                  const source = e.target.value as Condition["source"];
                  // A path value always exists, so presence checks don't apply.
                  if (source === "path") edit({ source, name: params[0], op: needsValue(c.op) ? c.op : "equals" });
                  else edit({ source, name: c.source === "path" ? "" : c.name });
                }}
              >
                {Object.entries(SOURCES).map(([k, label]) => (
                  <option key={k} value={k} disabled={k === "path" && params.length === 0}>
                    {label}
                  </option>
                ))}
              </select>
              {c.source === "path" ? (
                <select aria-label={`${n} name`} className={`${mono} px-2`} value={c.name} onChange={(e) => edit({ name: e.target.value })}>
                  {params.map((p) => (
                    <option key={p}>{p}</option>
                  ))}
                </select>
              ) : (
                <input
                  aria-label={`${n} name`}
                  className={mono}
                  value={c.name}
                  onChange={(e) => edit({ name: e.target.value })}
                  placeholder={EXAMPLES[c.source]}
                  autoComplete="off"
                  autoCapitalize="off"
                  spellCheck={false}
                />
              )}
              <select aria-label={`${n} comparison`} className="field px-2 max-sm:col-start-1" value={c.op} onChange={(e) => edit({ op: e.target.value as Condition["op"] })}>
                {Object.entries(OPS)
                  .filter(([op]) => c.source !== "path" || needsValue(op as Condition["op"]))
                  .map(([op, label]) => (
                    <option key={op} value={op}>
                      {label}
                    </option>
                  ))}
              </select>
              {needsValue(c.op) ? (
                <input
                  aria-label={`${n} value`}
                  className={mono}
                  value={c.value}
                  onChange={(e) => edit({ value: e.target.value })}
                  placeholder={c.op === "regex" ? "^\\d+$" : "Value"}
                  autoComplete="off"
                  autoCapitalize="off"
                  spellCheck={false}
                />
              ) : (
                <span className="max-sm:hidden" />
              )}
              <IconButton label={`Remove condition ${i + 1}`} className="max-sm:col-start-3 max-sm:row-start-1" onClick={() => onChange(value.filter((_, j) => j !== i))}>
                <X size={15} />
              </IconButton>
            </li>
          );
        })}
      </ul>
      <Message error={error} hint={value.length === 0 ? "None. Add one to check a query parameter, header, path value or body field." : value.length > 1 ? "All of them must hold." : undefined} />
    </div>
  );
}
