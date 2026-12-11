import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { agentForLocation, listAgentSummaries, MASTER, type AgentSummary } from "@/lib/agents";

// The agents every signed-in user may see (GET /api/agents), to name the
// places monitors run from. Null until the list is read, and while it can't
// be: name places without it then. Read again each time `reload` changes;
// a failed read keeps the list read before.
export function useAgentSummaries(reload = 0): AgentSummary[] | null {
  const [agents, setAgents] = useState<AgentSummary[] | null>(null);

  useEffect(() => {
    let current = true;
    listAgentSummaries().then(
      (list) => current && setAgents(list),
      () => {},
    );
    return () => {
      current = false;
    };
  }, [reload]);

  return agents;
}

// Names a location: "This server" for MASTER, else the agent's name, or
// "Agent #<id>" for an agent the list doesn't have (yet).
export function useLocationName(agents: readonly AgentSummary[] | null): (location: string) => string {
  const t = useTranslations("Locations");
  return (location) => {
    if (location === MASTER) return t("thisServer");
    return agentForLocation(location, agents ?? [])?.name ?? t("unknownAgent", { id: location });
  };
}
