"use client";

import { cn } from "cn";
import { BellRingIcon, KeyRoundIcon, MoreHorizontalIcon, PencilIcon, PlusIcon, ServerIcon, Trash2Icon } from "lucide-react";
import { useFormatter, useNow, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useLiveEvents, type AgentStateEvent } from "@/hooks/use-live-events";
import {
  createAgent,
  deleteAgent,
  listAgents,
  newEnrollmentToken,
  updateAgent,
  type Agent,
  type AgentStatus,
  type WithEnrollment,
} from "@/lib/agents";

import { AgentNameDialog } from "./agent-name-dialog";
import { EnrollmentDialog } from "./enrollment-dialog";
import { LocalAlertsDialog } from "./local-alerts-dialog";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; agents: Agent[] };

// An action that asks first: a new token for an enrolled agent ends its
// current install once used, and revoking removes the agent.
type Confirm = { kind: "token" | "revoke"; agent: Agent };

const DOT: Record<AgentStatus, string> = {
  pending: "bg-warning",
  online: "bg-success",
  offline: "bg-destructive",
};

// The agents page: every agent with its state and the machine it runs on,
// and the actions an admin may take on it. A state change shows live.
export function Agents() {
  const t = useTranslations("Agents");
  const [state, setState] = useState<State>({ kind: "loading" });
  const [creating, setCreating] = useState(false);
  // The agent being renamed stays while the dialog animates out.
  const [renaming, setRenaming] = useState<Agent | null>(null);
  const [renameOpen, setRenameOpen] = useState(false);
  // The agent whose local alerts are set stays while the dialog animates out.
  const [alerting, setAlerting] = useState<Agent | null>(null);
  const [alertsOpen, setAlertsOpen] = useState(false);
  // The last action asked about stays while the dialog animates out.
  const [confirm, setConfirm] = useState<Confirm | null>(null);
  const [confirming, setConfirming] = useState(false);
  const [enrollment, setEnrollment] = useState<WithEnrollment | null>(null);

  // A list read again keeps the one shown when it fails.
  const load = useCallback(() => {
    listAgents().then(
      (agents) => setState({ kind: "ready", agents }),
      () => setState((s) => (s.kind === "ready" ? s : { kind: "failed" })),
    );
  }, []);

  useEffect(load, [load]);

  useLiveEvents({
    // Changes sent while the stream was down are lost, so read the list again.
    onOpen: load,
    // An agent that comes back online was seen at that moment.
    agent_state: (e: AgentStateEvent) =>
      setState((s) =>
        s.kind === "ready"
          ? {
              kind: "ready",
              agents: s.agents.map((a) =>
                a.id === e.agent_id
                  ? { ...a, status: e.to, last_seen_at: e.to === "online" ? e.at : a.last_seen_at }
                  : a,
              ),
            }
          : s,
      ),
  });

  function retry() {
    setState({ kind: "loading" });
    load();
  }

  // Puts a changed or new agent in the list, kept sorted by name.
  function put(agent: Agent) {
    setState((s) => {
      if (s.kind !== "ready") return s;
      const others = s.agents.filter((a) => a.id !== agent.id);
      return { kind: "ready", agents: [...others, agent].sort((a, b) => a.name.localeCompare(b.name)) };
    });
  }

  function remove(agent: Agent) {
    setState((s) => (s.kind === "ready" ? { kind: "ready", agents: s.agents.filter((a) => a.id !== agent.id) } : s));
  }

  async function create(name: string) {
    const answer = await createAgent(name);
    setCreating(false);
    put(answer.agent);
    setEnrollment(answer);
  }

  async function rename(name: string) {
    if (!renaming) return;
    put(await updateAgent(renaming.id, { name }));
    setRenameOpen(false);
  }

  async function issueToken(agent: Agent) {
    try {
      const answer = await newEnrollmentToken(agent.id);
      put(answer.agent);
      setEnrollment(answer);
    } catch {
      toast.error(t("failed"));
    }
  }

  async function revoke(agent: Agent) {
    try {
      await deleteAgent(agent.id);
      remove(agent);
      toast.success(t("revoked", { name: agent.name }));
    } catch {
      toast.error(t("failed"));
    }
  }

  function ask(next: Confirm) {
    setConfirm(next);
    setConfirming(true);
  }

  function confirmed() {
    if (!confirm) return;
    if (confirm.kind === "revoke") void revoke(confirm.agent);
    else void issueToken(confirm.agent);
  }

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-8 w-32" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }

  if (state.kind === "failed") {
    return (
      <div className="flex flex-col items-start gap-4">
        <p className="text-muted-foreground">{t("loadFailed")}</p>
        <Button variant="outline" onClick={retry}>
          {t("retry")}
        </Button>
      </div>
    );
  }

  const dialogs = (
    <>
      <AgentNameDialog mode="create" open={creating} onOpenChange={setCreating} onSave={create} />

      <AgentNameDialog
        mode="rename"
        open={renameOpen}
        onOpenChange={setRenameOpen}
        initialName={renaming?.name}
        onSave={rename}
      />

      <LocalAlertsDialog
        open={alertsOpen}
        onOpenChange={setAlertsOpen}
        agent={alerting}
        onSaved={(agent) => {
          put(agent);
          setAlertsOpen(false);
        }}
      />

      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          {confirm && (
            <>
              <AlertDialogHeader>
                <AlertDialogTitle>
                  {t(confirm.kind === "revoke" ? "revokeTitle" : "tokenTitle", { name: confirm.agent.name })}
                </AlertDialogTitle>
                <AlertDialogDescription>
                  {t(confirm.kind === "revoke" ? "revokeDescription" : "tokenDescription")}
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
                <AlertDialogAction variant={confirm.kind === "revoke" ? "destructive" : "default"} onClick={confirmed}>
                  {t(confirm.kind === "revoke" ? "revoke" : "newToken")}
                </AlertDialogAction>
              </AlertDialogFooter>
            </>
          )}
        </AlertDialogContent>
      </AlertDialog>

      <EnrollmentDialog answer={enrollment} onClose={() => setEnrollment(null)} />
    </>
  );

  if (state.agents.length === 0) {
    return (
      <>
        <Empty className="border border-dashed border-input bg-card/50 py-16">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ServerIcon />
            </EmptyMedia>
            <EmptyTitle>{t("empty")}</EmptyTitle>
            <EmptyDescription>{t("emptyDescription")}</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button onClick={() => setCreating(true)}>
              <PlusIcon />
              {t("add")}
            </Button>
          </EmptyContent>
        </Empty>
        {dialogs}
      </>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <Button className="self-start" onClick={() => setCreating(true)}>
        <PlusIcon />
        {t("add")}
      </Button>

      <div className="border bg-card shadow-node">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("name")}</TableHead>
              <TableHead>{t("status")}</TableHead>
              <TableHead className="hidden sm:table-cell">{t("lastSeen")}</TableHead>
              <TableHead className="hidden md:table-cell">{t("version")}</TableHead>
              <TableHead className="hidden md:table-cell">{t("host")}</TableHead>
              <TableHead className="w-12">
                <span className="sr-only">{t("actions")}</span>
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {state.agents.map((agent) => (
              <AgentRow
                key={agent.id}
                agent={agent}
                onNewToken={() => {
                  if (agent.enrolled_at) ask({ kind: "token", agent });
                  else void issueToken(agent);
                }}
                onRename={() => {
                  setRenaming(agent);
                  setRenameOpen(true);
                }}
                onLocalAlerts={() => {
                  setAlerting(agent);
                  setAlertsOpen(true);
                }}
                onRevoke={() => ask({ kind: "revoke", agent })}
              />
            ))}
          </TableBody>
        </Table>
      </div>

      {dialogs}
    </div>
  );
}

type AgentActionsProps = {
  agent: Agent;
  onNewToken: () => void;
  onRename: () => void;
  onLocalAlerts: () => void;
  onRevoke: () => void;
};

function AgentRow({ agent, ...actions }: AgentActionsProps) {
  const t = useTranslations("Agents");
  const format = useFormatter();
  const now = useNow({ updateInterval: 30_000 });

  const expires = agent.enrollment_expires_at ? new Date(agent.enrollment_expires_at) : null;
  const seen = agent.last_seen_at ? new Date(agent.last_seen_at) : null;

  return (
    <TableRow>
      <TableCell>
        <div className="flex min-w-0 flex-col">
          <div className="flex min-w-0 items-center gap-2">
            <span className="truncate">{agent.name}</span>
            {/* The agent holds copies of channel secrets. */}
            {agent.allow_local_alerts && <Badge variant="secondary">{t("localAlerts")}</Badge>}
          </div>
          {agent.status === "pending" && (
            <span className="text-xs text-muted-foreground">
              {expires && expires > now
                ? t("waiting", { time: format.dateTime(expires, { dateStyle: "medium", timeStyle: "short" }) })
                : t("expired")}
            </span>
          )}
        </div>
      </TableCell>
      <TableCell>
        <Badge variant="outline">
          <span aria-hidden className={cn("size-1.5 rounded-full", DOT[agent.status])} />
          {t(`statuses.${agent.status}`)}
        </Badge>
      </TableCell>
      <TableCell className="hidden sm:table-cell">
        {/* `now` ticks every 30 s, so a request that just arrived can be newer. */}
        {seen ? format.relativeTime(seen, Math.max(now.getTime(), seen.getTime())) : t("never")}
      </TableCell>
      <TableCell className="hidden font-mono text-xs md:table-cell">{agent.version || "—"}</TableCell>
      <TableCell className="hidden md:table-cell">
        {agent.hostname ? (
          <div className="flex min-w-0 flex-col">
            <span className="truncate">{agent.hostname}</span>
            {agent.os && (
              <span className="text-xs text-muted-foreground">
                {agent.arch ? `${agent.os}/${agent.arch}` : agent.os}
              </span>
            )}
          </div>
        ) : (
          "—"
        )}
      </TableCell>
      <TableCell className="text-right">
        <AgentActions agent={agent} {...actions} />
      </TableCell>
    </TableRow>
  );
}

function AgentActions({ agent, onNewToken, onRename, onLocalAlerts, onRevoke }: AgentActionsProps) {
  const t = useTranslations("Agents");

  // Not modal, so the dialog an item opens gets the focus and the pointer
  // back when the menu closes.
  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="icon-sm" aria-label={t("actionsFor", { name: agent.name })}>
          <MoreHorizontalIcon />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-52">
        <DropdownMenuItem onSelect={onNewToken}>
          <KeyRoundIcon />
          {t("newToken")}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onRename}>
          <PencilIcon />
          {t("rename")}
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={onLocalAlerts}>
          <BellRingIcon />
          {t("localAlerts")}
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" onSelect={onRevoke}>
          <Trash2Icon />
          {t("revoke")}
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
