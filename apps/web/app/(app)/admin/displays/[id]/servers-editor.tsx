"use client";

import { ArrowDownIcon, ArrowUpIcon, PlusIcon, ServerIcon, XIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";

import { Button } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { Agent } from "@/lib/agents";
import { MAX_DISPLAY_SERVERS, type DisplayServer } from "@/lib/displays";

// The servers of a display, in order: moved with the arrows, removed with
// the cross, and added from the agents that aren't on it yet. `errors` are
// the backend's problems by place, such as "servers.2.agent_id".
export function ServersEditor({
  servers,
  setServers,
  agents,
  errors,
}: {
  servers: DisplayServer[];
  setServers: (servers: DisplayServer[]) => void;
  agents: Pick<Agent, "id" | "name">[];
  errors: Record<string, string>;
}) {
  const t = useTranslations("DisplayEditor");
  const id = useId();
  const [picked, setPicked] = useState("");
  const onDisplay = new Set(servers.map((s) => s.agent_id));
  const available = agents.filter((a) => !onDisplay.has(a.id));

  function move(from: number, to: number) {
    const next = [...servers];
    const [server] = next.splice(from, 1);
    next.splice(to, 0, server);
    setServers(next);
  }

  function add() {
    const agent = available.find((a) => String(a.id) === picked);
    if (!agent) return;
    setServers([...servers, { agent_id: agent.id, agent_name: agent.name }]);
    setPicked("");
  }

  return (
    <div className="flex flex-col gap-4">
      {errors.servers && <FieldError>{errors.servers}</FieldError>}
      {servers.length === 0 ? (
        <Empty className="border border-dashed border-input bg-card/50 py-8">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ServerIcon />
            </EmptyMedia>
            <EmptyTitle>{t("noServers")}</EmptyTitle>
            {agents.length === 0 && (
              <EmptyDescription>
                {t.rich("noAgents", { link: (chunks) => <Link href="/admin/agents">{chunks}</Link> })}
              </EmptyDescription>
            )}
          </EmptyHeader>
        </Empty>
      ) : (
        <ol className="flex flex-col border bg-card shadow-node">
          {servers.map((server, i) => {
            const error = errors[`servers.${i}.agent_id`];
            return (
              <li key={server.agent_id} className="flex flex-col gap-1 border-b px-3 py-2 last:border-b-0">
                <div className="flex items-center gap-2">
                  <span className="min-w-0 flex-1 truncate text-sm font-medium">{server.agent_name}</span>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    disabled={i === 0}
                    onClick={() => move(i, i - 1)}
                    aria-label={t("moveUp", { name: server.agent_name })}
                  >
                    <ArrowUpIcon />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    disabled={i === servers.length - 1}
                    onClick={() => move(i, i + 1)}
                    aria-label={t("moveDown", { name: server.agent_name })}
                  >
                    <ArrowDownIcon />
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    size="icon-sm"
                    onClick={() => setServers(servers.filter((s) => s.agent_id !== server.agent_id))}
                    aria-label={t("removeServer", { name: server.agent_name })}
                  >
                    <XIcon />
                  </Button>
                </div>
                {error && <FieldError>{error}</FieldError>}
              </li>
            );
          })}
        </ol>
      )}

      {agents.length > 0 &&
        (available.length === 0 ? (
          <p className="text-sm text-muted-foreground">{t("allServersAdded")}</p>
        ) : (
          <Field orientation="horizontal" className="items-end">
            <div className="flex min-w-0 flex-1 flex-col gap-2">
              <FieldLabel htmlFor={id}>{t("pickServer")}</FieldLabel>
              <Select value={picked} onValueChange={setPicked}>
                <SelectTrigger id={id} className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {available.map((a) => (
                    <SelectItem key={a.id} value={String(a.id)}>
                      {a.name}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            <Button type="button" variant="outline" disabled={picked === "" || servers.length >= MAX_DISPLAY_SERVERS} onClick={add}>
              <PlusIcon />
              {t("addServer")}
            </Button>
          </Field>
        ))}
    </div>
  );
}
