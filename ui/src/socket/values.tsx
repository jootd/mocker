import type { EditorView } from "@codemirror/view";
import { Braces } from "lucide-react";
import { DropdownMenu as M } from "radix-ui";
import type { RefObject } from "react";
import type { Condition } from "../api";
import { pathParams } from "../lib";

const named = (conditions: Condition[], source: Condition["source"]) => [...new Set(conditions.filter((c) => c.source === source && c.name && c.op !== "absent").map((c) => c.name))];

/** Inserts a placeholder at the cursor. Also opens above dialogs. */
export function ValueMenu({ path, conditions, answers, editor }: { path: string; conditions: Condition[]; /** Whether there is a message of the app to take fields from. */ answers: boolean; editor: RefObject<EditorView | null> }) {
  const fields = named(conditions, "body");
  const queries = named(conditions, "query");
  const groups: { heading: string; items: [string, string][] }[] = [
    { heading: "From the app's message", items: answers ? (fields.length ? fields : ["type"]).map((f) => [`body.${f}`, "Field of the message"]) : [] },
    {
      heading: "From the connection",
      items: [...pathParams(path).map((p): [string, string] => [`path.${p}`, "Part of the address"]), ...(queries.length ? queries : ["token|none"]).map((q): [string, string] => [`query.${q}`, q.includes("|") ? "From the query, or “none”" : "From the query"])],
    },
    {
      heading: "Generated",
      items: [
        ["now", "Current time, ISO 8601"],
        ["timestamp", "Unix time in seconds"],
        ["randomInt 1 100", "Random whole number"],
        ["uuid", "New id each time"],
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
          className="z-[60] w-96 max-w-[calc(100vw-24px)] animate-pop overflow-hidden rounded-lg border border-line-strong bg-raised p-1"
        >
          {groups
            .filter((g) => g.items.length > 0)
            .map((g) => (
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
