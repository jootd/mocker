import { useQueryClient } from "@tanstack/react-query";
import { Send } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import type { ApiError } from "../api";
import { maskPlaceholders, MOD, plural } from "../lib";
import { Button, Dialog, Message } from "../ui";
import { sockets, type Connection, type Format, type SocketEndpoint } from "./api";
import { BodyEditor, Choice, focusEditor, FORMATS } from "./parts";

/** Sends and refreshes the log. Returns what is wrong, or "". */
function useSend(endpointId: number) {
  const client = useQueryClient();
  const [busy, setBusy] = useState(false);
  const send = async (body: string, format: Format, connection: number) => {
    setBusy(true);
    try {
      const { sent } = await sockets.send(endpointId, { body, format, template: true, connection });
      if (!connection) toast.success(`Sent to ${plural(sent, "connection")}`);
      return "";
    } catch (e) {
      const err = e as ApiError;
      return err.fields?.body ?? err.message;
    } finally {
      setBusy(false);
      void client.invalidateQueries({ queryKey: ["socket-connection"] });
      void client.invalidateQueries({ queryKey: ["socket-connections", endpointId] });
    }
  };
  return { busy, send };
}

/** Stays open, to send several messages in a row. */
export function SendDialog({ endpoint, open, onClose }: { endpoint: SocketEndpoint; open: Connection[]; onClose: () => void }) {
  const [to, setTo] = useState(0);
  const [body, setBody] = useState("");
  const [sent, setSent] = useState<{ body: string; format: Format }[]>([]);
  const box = useRef<HTMLDivElement>(null);
  const [format, setFormat] = useState<Format>("json");
  const [error, setError] = useState("");
  const { busy, send } = useSend(endpoint.id);
  const gone = open.length === 0 || (to !== 0 && !open.some((c) => c.id === to));
  const ready = !busy && !gone && body.trim() !== "";
  useEffect(() => focusEditor(box.current), []);
  const submit = async () => {
    if (!ready) return;
    const problem = await send(body, format, to);
    setError(problem);
    if (problem) return;
    setSent((l) => [{ body, format }, ...l.filter((s) => s.body !== body)].slice(0, 5));
    // Ready for the next one, unless it was typed in the meantime.
    setBody((now) => (now === body ? "" : now));
    focusEditor(box.current);
  };
  return (
    <Dialog title="Send now" description="Goes to apps that are connected right now. No rule is changed." onClose={onClose}>
      <div
        ref={box}
        onKeyDown={(e) => {
          if ((e.metaKey || e.ctrlKey) && e.key === "Enter") {
            e.preventDefault();
            e.stopPropagation();
            void submit();
          }
        }}
      >
        <div className="mb-4 flex flex-wrap items-end gap-3">
          <label className="min-w-0 flex-1 basis-48">
            <span className="mb-1.5 block text-muted">To</span>
            <select className="field" value={to} onChange={(e) => setTo(Number(e.target.value))}>
              <option value={0}>{open.length === 1 ? "The open connection" : `All ${open.length} connections`}</option>
              {open.map((c) => (
                <option key={c.id} value={c.id}>
                  {c.path}
                  {c.query && `?${c.query}`}, since {clock(c.time)}
                </option>
              ))}
              {to !== 0 && gone && <option value={to}>Closed connection</option>}
            </select>
          </label>
          <Choice name="send-format" label="Format" options={FORMATS} value={format} onChange={setFormat} />
        </div>
        <BodyEditor label="Message" value={body} onChange={(b) => (setBody(b), setError(""))} format={format} template path={endpoint.path} invalid={!!error} />
        <Message error={error || (gone ? (to ? "This connection is closed." : "Nobody is connected right now.") : undefined)} hint={format === "json" ? 'For example {"type": "ticker", "price": "99999"}' : undefined} />
        {sent.length > 0 && (
          <section aria-label="Sent" className="mt-4">
            <h3 className="mb-1 text-muted">Sent. Click one to use it again.</h3>
            <ul>
              {sent.map((s) => (
                <li key={s.body}>
                  <button
                    type="button"
                    className="block w-full truncate rounded px-2 py-1.5 text-left font-mono text-[13px] text-muted hover:bg-raised hover:text-ink pointer-coarse:py-3"
                    onClick={() => {
                      setBody(s.body);
                      setFormat(s.format);
                      setError("");
                      focusEditor(box.current);
                    }}
                  >
                    {s.body.slice(0, 200).replace(/\s+/g, " ")}
                  </button>
                </li>
              ))}
            </ul>
          </section>
        )}
      </div>
      <div className="mt-6 flex justify-end gap-2">
        <Button variant="ghost" onClick={onClose}>
          Close
        </Button>
        <Button variant="primary" disabled={!ready} onClick={submit}>
          <Send size={14} /> Send <span className="text-xs opacity-65 pointer-coarse:hidden">{MOD}↵</span>
        </Button>
      </div>
    </Dialog>
  );
}

/** One line under an open connection. JSON is recognised by itself. */
export function SendLine({ endpointId, connection }: { endpointId: number; connection: number }) {
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const { busy, send } = useSend(endpointId);
  return (
    <form
      className="border-t border-line px-4 py-3 lg:px-6"
      onSubmit={async (e) => {
        e.preventDefault();
        if (!text || busy) return;
        const problem = await send(text, looksLikeJson(text) ? "json" : "text", connection);
        setError(problem);
        if (!problem) setText("");
      }}
    >
      <div className="flex gap-2">
        <input
          aria-label="Message to this connection"
          className="field font-mono text-[13px]"
          value={text}
          onChange={(e) => (setText(e.target.value), setError(""))}
          placeholder='Send to this connection, like {"status": "delivered"}'
          autoComplete="off"
          spellCheck={false}
          aria-invalid={!!error}
        />
        <Button variant="primary" type="submit" className="h-9" disabled={!text || busy}>
          Send
        </Button>
      </div>
      <Message error={error} />
    </form>
  );
}

function looksLikeJson(text: string) {
  try {
    JSON.parse(maskPlaceholders(text));
    return !/^\s*\{\{[^{}]*\}\}\s*$/.test(text);
  } catch {
    return false;
  }
}

export const clock = (iso: string) => new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
