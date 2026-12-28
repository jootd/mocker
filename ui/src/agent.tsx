import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import { toast } from "sonner";
import { api } from "./api";
import { useAuth } from "./auth";
import { CopyButton } from "./endpoint";
import { Button, Dialog } from "./ui";

function Snippet({ label, copy, text }: { label: string; copy: string; text: string }) {
  return (
    <div>
      <div className="flex items-center justify-between">
        <span className="text-muted">{label}</span>
        <CopyButton text={text}>{copy}</CopyButton>
      </div>
      <pre className="mt-1 rounded-md border border-line bg-canvas px-3 py-2 font-mono text-[13px] break-all whitespace-pre-wrap">{text}</pre>
    </div>
  );
}

export function AgentDialog({ onClose }: { onClose: () => void }) {
  const auth = useAuth();
  const client = useQueryClient();
  const [secret, setSecret] = useState("");
  const [busy, setBusy] = useState(false);
  const url = `${window.location.origin}/_mocker/mcp`;
  const needsToken = !auth.data?.off;
  const header = `Authorization: Bearer ${secret}`;

  const create = async () => {
    setBusy(true);
    try {
      setSecret((await api.createToken("AI agent")).secret);
      await client.invalidateQueries({ queryKey: ["tokens"] });
    } catch (e) {
      toast.error((e as Error).message);
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      title="Connect an AI agent"
      description="Coding agents can create mocks, import specs and see why a call failed. They can also change and delete mocks, as you can here."
      onClose={onClose}
    >
      {needsToken && !secret ? (
        <>
          <p className="text-pretty text-muted">The agent logs in with its own access token, which you can revoke at any time.</p>
          <Button variant="primary" className="mt-5" disabled={busy} onClick={create}>
            Create token and show command
          </Button>
        </>
      ) : (
        <div className="space-y-4">
          <Snippet label="Claude Code" copy="command" text={`claude mcp add --transport http mocker ${url}${secret ? ` --header "${header}"` : ""}`} />
          <Snippet label="Other agents (MCP over HTTP)" copy="URL" text={url} />
          {secret && <Snippet label="with this header" copy="header" text={header} />}
          {secret && <p className="text-xs text-pretty text-faint">Copy it now. The token won't be shown again, but you can always create another.</p>}
        </div>
      )}
    </Dialog>
  );
}
