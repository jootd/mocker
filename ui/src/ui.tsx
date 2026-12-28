import { css } from "@codemirror/lang-css";
import { html } from "@codemirror/lang-html";
import { javascript } from "@codemirror/lang-javascript";
import { json } from "@codemirror/lang-json";
import { xml } from "@codemirror/lang-xml";
import { yaml } from "@codemirror/lang-yaml";
import { HighlightStyle, syntaxHighlighting } from "@codemirror/language";
import { linter, type Diagnostic } from "@codemirror/lint";
import { Decoration, EditorView, MatchDecorator, ViewPlugin, type DecorationSet, type ViewUpdate } from "@codemirror/view";
import type { Extension } from "@codemirror/state";
import { tags } from "@lezer/highlight";
import CodeMirror from "@uiw/react-codemirror";
import { Dialog as D } from "radix-ui";
import { maskPlaceholders, type Language } from "./lib";
import { useLayoutEffect, useMemo, useRef, useState, type ComponentProps, type ReactNode, type RefObject } from "react";

type Variant = "primary" | "quiet" | "ghost" | "danger";
const variants: Record<Variant, string> = {
  primary: "bg-accent text-accent-ink font-medium hover:bg-accent/90",
  quiet: "bg-raised text-ink hover:bg-line-strong",
  ghost: "text-muted hover:bg-raised hover:text-ink",
  danger: "bg-danger text-rail font-medium hover:bg-danger/90",
};

export function Button({ variant = "quiet", className = "", ...props }: ComponentProps<"button"> & { variant?: Variant }) {
  return (
    <button
      type="button"
      className={`inline-flex h-8 shrink-0 items-center justify-center gap-1.5 rounded-md px-3 whitespace-nowrap transition-colors disabled:pointer-events-none disabled:opacity-45 pointer-coarse:h-11 ${variants[variant]} ${className}`}
      {...props}
    />
  );
}

export function IconButton({ label, className = "", ...props }: ComponentProps<"button"> & { label: string }) {
  return (
    <button
      type="button"
      aria-label={label}
      title={label}
      className={`grid size-8 shrink-0 place-items-center rounded-md text-muted transition-colors hover:bg-raised hover:text-ink disabled:pointer-events-none disabled:opacity-35 pointer-coarse:size-11 ${className}`}
      {...props}
    />
  );
}

export const Kbd = ({ children }: { children: ReactNode }) => (
  <kbd className="rounded border border-line-strong px-1 font-sans text-xs text-faint">{children}</kbd>
);

/** Label, control and message. The id ties all three together. */
export function Field({ id, label, error, hint, children }: { id: string; label: string; error?: string; hint?: ReactNode; children: ReactNode }) {
  return (
    <div className="min-w-0">
      <label htmlFor={id} className="mb-1.5 block text-muted">
        {label}
      </label>
      {children}
      <Message id={`${id}-msg`} error={error} hint={hint} />
    </div>
  );
}

export function Message({ id, error, hint }: { id?: string; error?: string; hint?: ReactNode }) {
  if (!error && !hint) return null;
  return (
    <p id={id} role={error ? "alert" : undefined} className={`mt-1.5 text-xs ${error ? "text-danger" : "text-faint"}`}>
      {error || hint}
    </p>
  );
}

export function Dialog({ title, description, onClose, children }: { title: string; description?: ReactNode; onClose: () => void; children: ReactNode }) {
  return (
    <D.Root open onOpenChange={(open) => !open && onClose()}>
      <D.Portal>
        <D.Overlay className="fixed inset-0 z-40 animate-fade bg-rail/75" />
        <D.Content
          {...(description ? {} : { "aria-describedby": undefined })}
          className="fixed inset-x-4 top-[14vh] z-50 mx-auto max-h-[80vh] max-w-md animate-pop overflow-y-auto rounded-xl border border-line-strong bg-panel p-5"
        >
          <D.Title className="text-base font-medium tracking-tight">{title}</D.Title>
          {description && <D.Description className="mt-1.5 text-muted">{description}</D.Description>}
          <div className="mt-5">{children}</div>
        </D.Content>
      </D.Portal>
    </D.Root>
  );
}

export function Confirm({ title, description, action, onConfirm, onClose }: { title: string; description: ReactNode; action: string; onConfirm: () => Promise<unknown> | void; onClose: () => void }) {
  const [busy, setBusy] = useState(false);
  return (
    <Dialog title={title} description={description} onClose={onClose}>
      <div className="flex justify-end gap-2">
        <Button variant="ghost" onClick={onClose}>
          Cancel
        </Button>
        <Button
          variant="danger"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            await onConfirm();
            setBusy(false);
          }}
        >
          {action}
        </Button>
      </div>
    </Dialog>
  );
}

const theme = EditorView.theme(
  {
    "&": { color: "var(--color-ink)" },
    ".cm-scroller": { fontFamily: "var(--font-mono)", lineHeight: "1.6" },
    ".cm-content": { caretColor: "var(--color-accent)", padding: "10px 0" },
    ".cm-cursor": { borderLeftColor: "var(--color-accent)" },
    ".cm-gutters": { backgroundColor: "transparent", color: "var(--color-faint)", border: "none" },
    ".cm-activeLine, .cm-activeLineGutter": { backgroundColor: "transparent" },
    "&.cm-focused .cm-selectionBackground, .cm-selectionBackground": { backgroundColor: "rgb(185 214 107 / 0.18) !important" },
    ".cm-matchingBracket": { backgroundColor: "transparent !important" },
    "&.cm-focused .cm-matchingBracket": { backgroundColor: "var(--color-raised) !important", outline: "1px solid var(--color-line-strong)" },
    ".cm-tooltip": { backgroundColor: "var(--color-raised)", border: "1px solid var(--color-line-strong)", borderRadius: "6px" },
  },
  { dark: true },
);

// Warm greys only: structure shows through brightness, not hue.
const highlight = syntaxHighlighting(
  HighlightStyle.define([
    { tag: tags.propertyName, color: "#edeae4" },
    { tag: [tags.tagName, tags.keyword, tags.className, tags.definition(tags.propertyName)], color: "#edeae4" },
    { tag: [tags.string, tags.attributeValue], color: "#c9b99a" },
    { tag: [tags.comment, tags.processingInstruction, tags.documentMeta], color: "#908a80", fontStyle: "italic" },
    { tag: tags.attributeName, color: "#b3ab9e" },
    { tag: [tags.number, tags.bool, tags.null], color: "#e0cfae" },
    { tag: [tags.punctuation, tags.separator, tags.brace, tags.squareBracket, tags.angleBracket], color: "#908a80" },
  ]),
);

const jsonErrors = (template: boolean) => linter((view): Diagnostic[] => {
  const doc = view.state.doc.toString();
  const text = template ? maskPlaceholders(doc) : doc;
  if (!text.trim()) return [];
  try {
    JSON.parse(text);
    return [];
  } catch (e) {
    const message = (e as Error).message;
    const at = /position (\d+)/.exec(message);
    const from = Math.min(at ? Number(at[1]) : text.length, text.length);
    return [{ from: Math.max(0, from === text.length ? from - 1 : from), to: Math.min(from + 1, text.length), severity: "error", message }];
  }
});

const marker = new MatchDecorator({ regexp: /\{\{[^{}\n]+\}\}/g, decoration: Decoration.mark({ class: "cm-placeholder-value" }) });
const placeholders = ViewPlugin.fromClass(
  class {
    decorations: DecorationSet;
    constructor(view: EditorView) {
      this.decorations = marker.createDeco(view);
    }
    update(u: ViewUpdate) {
      this.decorations = marker.updateDeco(u, this.decorations);
    }
  },
  { decorations: (v) => v.decorations },
);

const LANGUAGE: Record<Language, () => Extension[]> = {
  json: () => [json()],
  ndjson: () => [json()],
  html: () => [html()],
  xml: () => [xml()],
  css: () => [css()],
  javascript: () => [javascript()],
  yaml: () => [yaml()],
  text: () => [],
};

export function CodeEditor({ label, value, onChange, language, invalid, template = false, editor, minHeight = "120px" }: { label: string; value: string; onChange: (v: string) => void; language: Language; invalid?: boolean; template?: boolean; editor?: RefObject<EditorView | null>; minHeight?: string }) {
  const extensions = useMemo(
    () => [
      theme,
      highlight,
      EditorView.lineWrapping,
      EditorView.contentAttributes.of({ "aria-label": label }),
      ...LANGUAGE[language](),
      ...(language === "json" ? [jsonErrors(template)] : []),
      ...(template ? [placeholders] : []),
    ],
    [language, label, template],
  );

  // The library holds back outside changes (Discard, Format) for a while after
  // typing, and keys pressed meanwhile would bring the old text back.
  const view = useRef<EditorView | null>(null);
  const typed = useRef(value);
  useLayoutEffect(() => {
    const v = view.current;
    if (!v || value === typed.current) return;
    typed.current = value;
    if (v.state.doc.toString() !== value) v.dispatch({ changes: { from: 0, to: v.state.doc.length, insert: value } });
  }, [value]);

  return (
    <div
      className={`overflow-hidden rounded-md border transition-colors ${invalid ? "border-danger" : "border-line-strong focus-within:border-accent"}`}
    >
      <CodeMirror
        value={value}
        onCreateEditor={(v) => {
          view.current = v;
          if (editor) editor.current = v;
        }}
        onChange={(text) => {
          if (text === typed.current) return; // our own update, not an edit
          typed.current = text;
          onChange(text);
        }}
        extensions={extensions}
        theme="none"
        minHeight={minHeight}
        maxHeight="460px"
        // Tab must keep moving focus, or keyboard users get stuck here.
        indentWithTab={false}
        basicSetup={{ foldGutter: false, highlightActiveLine: false, highlightActiveLineGutter: false, autocompletion: false, searchKeymap: false, syntaxHighlighting: false }}
      />
    </div>
  );
}
