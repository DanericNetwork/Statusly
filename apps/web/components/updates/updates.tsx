"use client";

import { cn } from "cn";
import { CircleAlertIcon, CircleCheckIcon, CopyIcon, ExternalLinkIcon, RefreshCwIcon } from "lucide-react";
import Link from "next/link";
import { useFormatter, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { IncidentMarkdown } from "@/components/incidents/markdown";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  AGENT_DOCKER_COMMAND,
  KUBERNETES_COMMAND,
  AGENT_LINUX_COMMAND,
  MASTER_COMMAND,
  checkForUpdates,
  getUpdates,
  linkifyNotes,
  type AgentVersion,
  type Release,
  type UpdateStatus,
} from "@/lib/updates";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; status: UpdateStatus };

// The updates page: the version this server runs against the newest
// release, the notes of every release since, the agents behind, and the
// commands that update them.
export function Updates() {
  const t = useTranslations("Updates");
  const [state, setState] = useState<State>({ kind: "loading" });
  const [checking, setChecking] = useState(false);

  useEffect(() => {
    getUpdates().then(
      (status) => setState({ kind: "ready", status }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  const checkNow = useCallback(async () => {
    setChecking(true);
    try {
      const status = await checkForUpdates();
      setState({ kind: "ready", status });
      if (status.check_error) toast.error(t("checkFailed"));
    } catch {
      toast.error(t("checkFailed"));
    } finally {
      setChecking(false);
    }
  }, [t]);

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-6">
        <Skeleton className="h-40 w-full max-w-3xl" />
        <Skeleton className="h-64 w-full max-w-3xl" />
      </div>
    );
  }
  if (state.kind === "failed") {
    return (
      <Alert variant="destructive" className="max-w-3xl">
        <CircleAlertIcon />
        <AlertTitle>{t("loadFailed")}</AlertTitle>
      </Alert>
    );
  }

  const { status } = state;
  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <VersionCard status={status} checking={checking} onCheck={() => void checkNow()} />
      {status.changelog.length > 0 ? <Changelog status={status} /> : null}
      <AgentsCard status={status} />
      <CommandsCard target={status.target} />
    </div>
  );
}

function VersionCard({ status, checking, onCheck }: { status: UpdateStatus; checking: boolean; onCheck: () => void }) {
  const t = useTranslations("Updates");
  const format = useFormatter();

  let summary: React.ReactNode;
  if (!status.check_enabled) {
    summary = (
      <p className="text-sm text-muted-foreground">
        {t.rich("checkOff", {
          link: (chunks) => (
            <Link href="/admin/settings" className="underline underline-offset-4">
              {chunks}
            </Link>
          ),
        })}
      </p>
    );
  } else if (status.update_available && status.latest) {
    summary = (
      <Alert className="border-warning/40 bg-warning/10">
        <CircleAlertIcon className="text-warning" />
        <AlertTitle>{t("updateAvailable", { version: status.latest.tag })}</AlertTitle>
        <AlertDescription>{t("updateAvailableBody", { count: status.changelog.length })}</AlertDescription>
      </Alert>
    );
  } else if (status.latest && status.current_release) {
    summary = (
      <p className="flex items-center gap-2 text-sm">
        <CircleCheckIcon aria-hidden className="size-4 text-success" />
        {t("upToDate")}
      </p>
    );
  } else if (status.latest) {
    summary = <p className="text-sm text-muted-foreground">{t("devBuild")}</p>;
  } else if (status.check_error) {
    summary = <p className="text-sm text-destructive">{t("checkFailed")}</p>;
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("versionTitle")}</CardTitle>
        <CardDescription>
          {status.checked_at
            ? t("checkedAt", { when: format.dateTime(new Date(status.checked_at), { dateStyle: "medium", timeStyle: "short" }) })
            : t("versionDescription")}
        </CardDescription>
        {status.check_enabled ? (
          <CardAction>
            <Button variant="outline" size="sm" disabled={checking} onClick={onCheck}>
              <RefreshCwIcon className={cn(checking && "animate-spin")} />
              {t("checkNow")}
            </Button>
          </CardAction>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <dl className="grid grid-cols-2 gap-4 text-sm sm:max-w-md">
          <div className="flex flex-col gap-1">
            <dt className="text-muted-foreground">{t("running")}</dt>
            <dd className="font-mono text-base font-medium">{status.current}</dd>
          </div>
          <div className="flex flex-col gap-1">
            <dt className="text-muted-foreground">{t("latest")}</dt>
            <dd className="font-mono text-base font-medium">
              {status.latest ? (
                <a href={status.latest.url} target="_blank" rel="noreferrer" className="underline-offset-4 hover:underline">
                  {status.latest.tag}
                </a>
              ) : (
                "—"
              )}
            </dd>
          </div>
        </dl>
        {summary}
      </CardContent>
    </Card>
  );
}

function Changelog({ status }: { status: UpdateStatus }) {
  const t = useTranslations("Updates");
  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("changelogTitle")}</CardTitle>
        <CardDescription>
          {status.current_release ? t("changelogDescription", { version: status.current }) : t("changelogLatest")}
        </CardDescription>
        <CardAction>
          <Button variant="ghost" size="sm" asChild>
            <a href={`${status.repo_url}/releases`} target="_blank" rel="noreferrer">
              {t("allReleases")}
              <ExternalLinkIcon />
            </a>
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent className="flex flex-col divide-y">
        {status.changelog.map((release) => (
          <ReleaseNotes key={release.tag} release={release} />
        ))}
      </CardContent>
    </Card>
  );
}

function ReleaseNotes({ release }: { release: Release }) {
  const t = useTranslations("Updates");
  const format = useFormatter();
  return (
    <article className="flex flex-col gap-3 py-5 first:pt-0 last:pb-0">
      <header className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        <h3 className="font-heading text-base font-medium">
          <a href={release.url} target="_blank" rel="noreferrer" className="underline-offset-4 hover:underline">
            {release.name}
          </a>
        </h3>
        {release.name !== release.tag ? <span className="font-mono text-xs text-muted-foreground">{release.tag}</span> : null}
        {release.published_at ? (
          <time dateTime={release.published_at} className="text-xs text-muted-foreground">
            {format.dateTime(new Date(release.published_at), { dateStyle: "medium" })}
          </time>
        ) : null}
      </header>
      {release.notes.trim() ? (
        <IncidentMarkdown className="text-muted-foreground [&_h1,&_h2,&_h3,&_h4]:text-foreground">{linkifyNotes(release.notes)}</IncidentMarkdown>
      ) : (
        <p className="text-sm text-muted-foreground">{t("noNotes")}</p>
      )}
    </article>
  );
}

function AgentsCard({ status }: { status: UpdateStatus }) {
  const t = useTranslations("Updates");
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          {t("agentsTitle")}
          {status.outdated_agents > 0 ? (
            <Badge variant="outline" className="border-warning/30 bg-warning/10 text-warning">
              {t("agentsBehind", { count: status.outdated_agents })}
            </Badge>
          ) : null}
        </CardTitle>
        <CardDescription>
          {status.target ? t("agentsDescription", { version: status.target }) : t("agentsDescriptionNoTarget")}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {status.agents.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            {t.rich("noAgents", {
              link: (chunks) => (
                <Link href="/admin/agents" className="underline underline-offset-4">
                  {chunks}
                </Link>
              ),
            })}
          </p>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t("agentName")}</TableHead>
                <TableHead>{t("agentVersion")}</TableHead>
                <TableHead className="text-right">{t("agentState")}</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {status.agents.map((agent) => (
                <AgentRow key={agent.id} agent={agent} />
              ))}
            </TableBody>
          </Table>
        )}
      </CardContent>
    </Card>
  );
}

function AgentRow({ agent }: { agent: AgentVersion }) {
  const t = useTranslations("Updates");
  return (
    <TableRow>
      <TableCell className="font-medium">
        {agent.name}
        {agent.builtin ? <span className="ml-2 text-xs font-normal text-muted-foreground">{t("builtin")}</span> : null}
      </TableCell>
      <TableCell className="font-mono text-xs">{agent.version || "—"}</TableCell>
      <TableCell className="text-right">
        {agent.outdated ? (
          <Badge variant="outline" className="border-warning/30 bg-warning/10 text-warning">
            {t("outdated")}
          </Badge>
        ) : agent.version ? (
          <Badge variant="outline" className="border-success/30 bg-success/10 text-success">
            {t("current")}
          </Badge>
        ) : (
          <span className="text-xs text-muted-foreground">{t("notEnrolled")}</span>
        )}
      </TableCell>
    </TableRow>
  );
}

function CommandsCard({ target }: { target: string }) {
  const t = useTranslations("Updates");

  async function copy(text: string) {
    try {
      await navigator.clipboard.writeText(text);
      toast.success(t("copied"));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  const commands = {
    master: MASTER_COMMAND,
    linux: AGENT_LINUX_COMMAND,
    docker: AGENT_DOCKER_COMMAND,
    kubernetes: KUBERNETES_COMMAND,
  } as const;

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("commandsTitle")}</CardTitle>
        <CardDescription>{t("commandsDescription")}</CardDescription>
      </CardHeader>
      <CardContent>
        {/* min-w-0: the commands don't wrap, so without it they widen the card. */}
        <Tabs defaultValue="master" className="min-w-0">
          <TabsList aria-label={t("commandsTitle")}>
            {(Object.keys(commands) as (keyof typeof commands)[]).map((kind) => (
              <TabsTrigger key={kind} value={kind}>
                {t(`${kind}Tab`)}
              </TabsTrigger>
            ))}
          </TabsList>
          {(Object.keys(commands) as (keyof typeof commands)[]).map((kind) => (
            <TabsContent key={kind} value={kind} className="flex min-w-0 flex-col gap-3">
              <p className="text-sm text-muted-foreground">{t(`${kind}Hint`)}</p>
              <pre
                aria-label={t(`${kind}Tab`)}
                className="rounded-md border bg-muted px-3 py-2.5 font-mono text-xs leading-relaxed break-all whitespace-pre-wrap"
              >
                {commands[kind]}
              </pre>
              <div className="flex flex-wrap items-center gap-3">
                <Button type="button" variant="outline" size="sm" onClick={() => void copy(commands[kind])}>
                  <CopyIcon />
                  {t("copy")}
                </Button>
                {kind === "linux" && target ? (
                  <span className="text-xs text-muted-foreground">
                    {t.rich("pinHint", { flag: `| sh -s -- --version ${target}`, code: (chunks) => <code className="font-mono">{chunks}</code> })}
                  </span>
                ) : null}
              </div>
            </TabsContent>
          ))}
        </Tabs>
      </CardContent>
    </Card>
  );
}
