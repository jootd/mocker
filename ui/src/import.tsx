import { useQueryClient } from "@tanstack/react-query";
import { useRef, useState } from "react";
import { useNavigate } from "react-router";
import { toast } from "sonner";
import { api, type ApiError } from "./api";
import { plural } from "./lib";
import { Button, Dialog } from "./ui";

/** Opens the file picker, and asks what to do when a project already exists. */
export function useImport() {
  const input = useRef<HTMLInputElement>(null);
  const client = useQueryClient();
  const navigate = useNavigate();
  const [clash, setClash] = useState<{ file: string; message: string } | null>(null);
  const [notes, setNotes] = useState<string[]>([]);
  const [busy, setBusy] = useState(false);

  const run = async (file: string, existing?: "replace" | "copy") => {
    setBusy(true);
    try {
      const { projects: added, notes } = await api.importFile(file, existing);
      setNotes(notes);
      setClash(null);
      // Replaced endpoints have new ids, so cached lists must not be followed.
      await Promise.all([
        client.resetQueries({ queryKey: ["endpoints"] }),
        client.resetQueries({ queryKey: ["endpoint"] }),
        client.invalidateQueries({ queryKey: ["projects"] }),
      ]);
      toast.success(`Imported ${added.length === 1 ? added[0].name : plural(added.length, "project")}`);
      navigate(`/p/${added[0].id}`);
    } catch (e) {
      const err = e as ApiError;
      if (err.status === 409) setClash({ file, message: err.message });
      else toast.error("Nothing was imported", { description: err.message, duration: 10000 });
    } finally {
      setBusy(false);
    }
  };

  const element = (
    <>
      <input
        ref={input}
        type="file"
        accept=".json,.yaml,.yml,application/json,application/yaml"
        aria-label="OpenAPI or Mocker file"
        className="hidden"
        onChange={async (e) => {
          const file = e.target.files?.[0];
          e.target.value = ""; // so the same file can be picked again
          if (file) await run(await file.text());
        }}
      />
      {notes.length > 0 && (
        <Dialog title="Imported, with some gaps" description="Everything else in the file is live." onClose={() => setNotes([])}>
          <ul className="max-h-[40vh] space-y-2 overflow-y-auto text-muted">
            {notes.map((n) => (
              <li key={n} className="break-words">
                {n}
              </li>
            ))}
          </ul>
          <div className="mt-6 flex justify-end">
            <Button variant="primary" onClick={() => setNotes([])}>
              Got it
            </Button>
          </div>
        </Dialog>
      )}
      {clash && (
        <Dialog
          title={clash.message}
          description="Replacing removes its current endpoints and responses for good. Keeping both adds the import under a new name, so its URLs differ."
          onClose={() => setClash(null)}
        >
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="ghost" onClick={() => setClash(null)}>
              Cancel
            </Button>
            <Button disabled={busy} onClick={() => run(clash.file, "copy")}>
              Keep both
            </Button>
            <Button variant="danger" disabled={busy} onClick={() => run(clash.file, "replace")}>
              Replace
            </Button>
          </div>
        </Dialog>
      )}
    </>
  );
  return { pick: () => input.current?.click(), element };
}
