import { EditorView } from "@codemirror/view";
import { Switch } from "radix-ui";
import { useRef, type ReactNode } from "react";
import type { Condition } from "../api";
import { formatJson } from "../lib";
import { Button, CodeEditor } from "../ui";
import { toast } from "sonner";
import type { Format } from "./api";
import { ValueMenu } from "./values";

/** A few choices side by side. */
export function Choice<T extends string>({ name, label, options, value, onChange }: { name: string; label: string; options: [T, string][]; value: T; onChange: (v: T) => void }) {
  return (
    <fieldset className="inline-flex flex-wrap gap-0.5 rounded-lg bg-panel p-0.5">
      <legend className="sr-only">{label}</legend>
      {options.map(([v, text]) => (
        <label
          key={v}
          className="cursor-pointer rounded-md px-3 py-1.5 text-muted transition-colors hover:text-ink has-checked:bg-line-strong has-checked:text-ink has-focus-visible:outline-2 has-focus-visible:outline-accent pointer-coarse:py-3"
        >
          <input type="radio" name={name} className="sr-only" checked={value === v} onChange={() => onChange(v)} />
          {text}
        </label>
      ))}
    </fieldset>
  );
}

export const FORMATS: [Format, string][] = [
  ["json", "JSON"],
  ["text", "Text"],
];

export function Toggle({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: ReactNode }) {
  return (
    <label className="flex cursor-pointer items-start gap-3">
      <Switch.Root checked={checked} onCheckedChange={onChange} className="mt-0.5 h-5 w-9 shrink-0 rounded-full bg-line-strong p-0.5 transition-colors data-[state=checked]:bg-accent">
        <Switch.Thumb className="block size-4 rounded-full bg-ink transition-transform data-[state=checked]:translate-x-4 data-[state=checked]:bg-accent-ink" />
      </Switch.Root>
      <span>{children}</span>
    </label>
  );
}

/** Digits only; an emptied box counts as 0. */
export function NumberInput({ id, label, value, onChange, invalid, className = "" }: { id?: string; label?: string; value: number; onChange: (n: number) => void; invalid?: boolean; className?: string }) {
  return (
    <input
      id={id}
      aria-label={label}
      inputMode="numeric"
      className={`field font-mono text-[13px] tabular-nums ${className}`}
      value={String(value)}
      onChange={(e) => onChange(Number(e.target.value.replace(/\D/g, "").slice(0, 6)))}
      aria-invalid={invalid}
    />
  );
}

/** Puts the cursor in the code editor inside box, which is created a moment after it is rendered. */
export function focusEditor(box: HTMLElement | null) {
  const timer = setTimeout(() => {
    const content = box?.querySelector<HTMLElement>(".cm-content");
    // Not content.focus(): without a text cursor, Firefox ignores what is typed.
    if (content) EditorView.findFromDOM(content)?.focus();
  }, 30);
  return () => clearTimeout(timer);
}

/** Something to send, with the tools to write it. */
export function BodyEditor({ label, value, onChange, format, template, path, conditions = [], answers = false, invalid, children }: {
  label: string;
  value: string;
  onChange: (v: string) => void;
  format: Format;
  template: boolean;
  path: string;
  conditions?: Condition[];
  /** Whether this answers a message of the app, whose fields can be used. */
  answers?: boolean;
  invalid?: boolean;
  children?: ReactNode;
}) {
  const editor = useRef<EditorView | null>(null);
  return (
    <div
      onPasteCapture={(e) => {
        // {} is only there to start from. JSON pasted next to it would be invalid.
        const text = e.clipboardData.getData("text/plain");
        if (format !== "json" || value.trim() !== "{}" || !/^\s*[[{]/.test(text)) return;
        e.preventDefault();
        e.stopPropagation();
        onChange(text);
      }}
    >
      <div className="mb-1.5 flex min-h-8 flex-wrap items-center gap-1 whitespace-nowrap">
        <div className="mr-auto flex items-center gap-2 text-muted">{children ?? label}</div>
        {template && <ValueMenu path={path} conditions={conditions} answers={answers} editor={editor} />}
        {format === "json" && (
          <Button
            variant="ghost"
            className="h-7 px-2"
            onClick={() => {
              const out = formatJson(value, template);
              if (out === null) toast.error("Can't format this: it isn't valid JSON yet.");
              else onChange(out);
            }}
          >
            Format
          </Button>
        )}
      </div>
      <CodeEditor label={label} value={value} onChange={onChange} language={format} template={template} editor={editor} invalid={invalid} minHeight="64px" />
    </div>
  );
}
