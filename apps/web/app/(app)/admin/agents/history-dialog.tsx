"use client";

import { cn } from "cn";
import { useFormatter, useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { listAgentEvents, type Agent, type AgentEvent, type AgentEventKind } from "@/lib/agents";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; events: AgentEvent[] };

const DOT: Record<AgentEventKind, string> = {
  online: "bg-success",
  offline: "bg-destructive",
  host_reachable: "bg-success",
  host_unreachable: "bg-destructive",
  host_unknown: "bg-muted-foreground",
};

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // The agent whose history is shown. It stays while the dialog animates out.
  agent: Agent | null;
};

// An agent's timeline, newest first: when it went offline and came back,
// and what the check of its host saw each time it went offline.
export function HistoryDialog({ open, onOpenChange, agent }: Props) {
  const t = useTranslations("HostCheck");
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 sm:max-w-lg">
        {agent && (
          <>
            <DialogHeader className="border-b p-5">
              <DialogTitle>{t("historyTitle", { name: agent.name })}</DialogTitle>
              <DialogDescription>{t("historyDescription")}</DialogDescription>
            </DialogHeader>
            <Timeline key={agent.id} agent={agent} />
            <DialogFooter className="m-0">
              <DialogClose asChild>
                <Button type="button" variant="outline">
                  {t("close")}
                </Button>
              </DialogClose>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

function Timeline({ agent }: { agent: Agent }) {
  const t = useTranslations("HostCheck");
  const format = useFormatter();
  const [state, setState] = useState<State>({ kind: "loading" });

  useEffect(() => {
    let live = true;
    listAgentEvents(agent.id).then(
      (events) => live && setState({ kind: "ready", events }),
      () => live && setState({ kind: "failed" }),
    );
    return () => {
      live = false;
    };
  }, [agent.id]);

  return (
    <div className="min-h-0 flex-1 overflow-y-auto p-5">
      {state.kind === "loading" && <Skeleton className="h-24 w-full" />}
      {state.kind === "failed" && <p className="text-sm text-muted-foreground">{t("historyFailed")}</p>}
      {state.kind === "ready" && state.events.length === 0 && (
        <p className="text-sm text-muted-foreground">{t("historyEmpty")}</p>
      )}
      {state.kind === "ready" && state.events.length > 0 && (
        <ol className="flex flex-col gap-3">
          {state.events.map((e) => (
            <li key={e.id} className="flex items-start gap-3 text-sm">
              <span aria-hidden className={cn("mt-1.5 size-2 shrink-0 rounded-full", DOT[e.kind])} />
              <div className="flex min-w-0 flex-col">
                <span>{t(`events.${e.kind}`)}</span>
                <span className="text-xs text-muted-foreground">
                  <time dateTime={e.at}>{format.dateTime(new Date(e.at), { dateStyle: "medium", timeStyle: "medium" })}</time>
                  {e.message && <span className="break-words"> · {e.message}</span>}
                </span>
              </div>
            </li>
          ))}
        </ol>
      )}
    </div>
  );
}
