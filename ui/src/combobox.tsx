import { Command } from "cmdk";
import { Check, ChevronsUpDown } from "lucide-react";
import { Popover } from "radix-ui";
import { useState } from "react";
import type { OptionGroup } from "./lib";

/** A searchable dropdown that also takes a typed value, when `custom` accepts it. */
export function Combobox({ id, value, onChange, groups, placeholder, custom, invalid }: {
  id: string;
  value: string;
  onChange: (v: string) => void;
  groups: OptionGroup[];
  placeholder: string;
  custom: (typed: string) => boolean;
  invalid: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState("");
  const typed = query.trim();
  const known = groups.some((g) => g.options.some((o) => o.value === typed));
  const pick = (v: string) => {
    onChange(v);
    setOpen(false);
  };
  const item = "flex min-h-8 items-center gap-3 rounded px-2 py-1 data-[selected=true]:bg-line-strong pointer-coarse:min-h-11";

  return (
    <Popover.Root
      open={open}
      onOpenChange={(o) => {
        setOpen(o);
        setQuery("");
      }}
    >
      <Popover.Trigger
        id={id}
        aria-invalid={invalid}
        aria-describedby={`${id}-msg`}
        className="field flex items-center gap-2 text-left font-mono text-[13px]"
      >
        <span className={`min-w-0 flex-1 truncate ${value ? "" : "text-faint"}`}>{value || "None"}</span>
        <ChevronsUpDown size={14} className="shrink-0 text-faint" />
      </Popover.Trigger>
      <Popover.Portal>
        <Popover.Content
          align="start"
          sideOffset={4}
          collisionPadding={12}
          className="z-30 w-80 max-w-[calc(100vw-24px)] animate-pop overflow-hidden rounded-lg border border-line-strong bg-raised"
        >
          <Command
            loop
            defaultValue={value}
            // Plain substring: fuzzy matching makes "40" find 504.
            filter={(v, search, keywords) => ([v, ...(keywords ?? [])].join(" ").toLowerCase().includes(search.trim().toLowerCase()) ? 1 : 0)}
          >
            <Command.Input
              autoFocus
              value={query}
              onValueChange={setQuery}
              placeholder={placeholder}
              className="h-10 w-full border-b border-line-strong bg-transparent px-3 outline-none pointer-coarse:text-base"
            />
            <Command.List className="max-h-[min(20rem,50vh)] overflow-y-auto p-1">
              <Command.Empty className="px-2 py-4 text-center text-muted">Nothing matches.</Command.Empty>
              {groups.map((g) => (
                <Command.Group
                  key={g.heading}
                  heading={g.heading}
                  className="[&_[cmdk-group-heading]]:px-2 [&_[cmdk-group-heading]]:py-1.5 [&_[cmdk-group-heading]]:text-xs [&_[cmdk-group-heading]]:text-faint"
                >
                  {g.options.map((o) => (
                    <Command.Item key={o.value} value={o.value} keywords={[o.text ?? "", g.heading]} onSelect={() => pick(o.value)} className={item}>
                      <span className="font-mono text-[13px]">{o.value}</span>
                      <span className="min-w-0 flex-1 text-muted">{o.text}</span>
                      {o.value === value && <Check size={14} className="shrink-0 text-accent" />}
                    </Command.Item>
                  ))}
                </Command.Group>
              ))}
              {typed && !known && custom(typed) && (
                <Command.Item value={`custom ${typed}`} keywords={[typed]} onSelect={() => pick(typed)} className={item}>
                  <span className="text-muted">Use</span>
                  <span className="min-w-0 font-mono text-[13px] break-all">{typed}</span>
                </Command.Item>
              )}
            </Command.List>
          </Command>
        </Popover.Content>
      </Popover.Portal>
    </Popover.Root>
  );
}
