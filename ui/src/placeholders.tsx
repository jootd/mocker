import type { EditorView } from "@codemirror/view";
import { Braces } from "lucide-react";
import { DropdownMenu as M } from "radix-ui";
import type { RefObject } from "react";
import type { Condition } from "./api";
import { pathParams } from "./lib";

/** Inserts a placeholder at the cursor. Lists the endpoint's own values first. */
export function PlaceholderMenu({ path, conditions, editor }: { path: string; conditions: Condition[]; editor: RefObject<EditorView | null> }) {
  const query = [...new Set(conditions.filter((c) => c.source === "query" && c.name && c.op !== "absent").map((c) => c.name))];
  const fields = [...new Set(conditions.filter((c) => c.source === "body" && c.name && c.op !== "absent").map((c) => c.name))];
  const groups: { heading: string; items: [string, string][] }[] = [
    {
      heading: "From the request",
      items: [
        ...pathParams(path).map((p): [string, string] => [`path.${p}`, "Path value"]),
        ...(query.length ? query : ["page|1"]).map((q): [string, string] => [`query.${q}`, q.includes("|") ? "Query, or 1 if missing" : "Query value"]),
        ...(fields.length ? fields : ["email"]).map((f): [string, string] => [`body.${f}`, "Field of a JSON or form body"]),
        ["header.X-Request-Id", "Header value"],
      ],
    },
    {
      heading: "Generated",
      items: [
        ["uuid", "New id each time"],
        ["now", "Current time, ISO 8601"],
        ["timestamp", "Unix time in seconds"],
        ["randomInt 1 100", "Random whole number"],
      ],
    },
  ];
  return (
    <M.Root>
      <M.Trigger className="inline-flex h-7 items-center gap-1.5 rounded-md px-2 text-muted transition-colors hover:bg-raised hover:text-ink data-[state=open]:bg-raised pointer-coarse:h-11">
        <Braces size={14} /> Insert value
      </M.Trigger>
      <M.Portal>
        <M.Content
          align="end"
          sideOffset={4}
          collisionPadding={12}
          onCloseAutoFocus={(e) => {
            // Back to the text, not the button, to keep typing.
            e.preventDefault();
            editor.current?.focus();
          }}
          className="z-30 w-96 max-w-[calc(100vw-24px)] animate-pop overflow-hidden rounded-lg border border-line-strong bg-raised p-1"
        >
          {groups.map((g) => (
            <M.Group key={g.heading}>
              <M.Label className="px-2 py-1.5 text-xs text-faint">{g.heading}</M.Label>
              {g.items.map(([expr, help]) => (
                <M.Item
                  key={expr}
                  onSelect={() => {
                    const view = editor.current;
                    if (view) view.dispatch(view.state.replaceSelection(`{{${expr}}}`));
                  }}
                  className="flex min-h-8 items-center justify-between gap-3 rounded px-2 py-1 outline-none data-highlighted:bg-line-strong pointer-coarse:min-h-11"
                >
                  <span className="font-mono text-[13px]">{`{{${expr}}}`}</span>
                  <span className="text-right text-xs text-faint">{help}</span>
                </M.Item>
              ))}
            </M.Group>
          ))}
        </M.Content>
      </M.Portal>
    </M.Root>
  );
}
