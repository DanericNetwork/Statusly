"use client";

import { ContainerIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { useWatch } from "react-hook-form";
import { z } from "zod";

import { FieldGroup } from "@/components/ui/field";
import { getAgentContainers, MASTER, type AgentContainers } from "@/lib/agents";

import { SwitchField, TextInputField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "docker" (internal/check/dockercheck): reads a container's state from
// the Docker on the agent's host. Up while it runs, and with "healthy
// required" only while Docker reports it healthy. Agent only: it checks the
// server it runs on.

const MAX_CONTAINER = 255;

// A Docker name or ID; Docker writes names with a leading "/", which the
// backend takes too.
const CONTAINER = /^\/?[A-Za-z0-9][A-Za-z0-9_.-]*$/;

const configSchema = z.object({
  container: z.string().trim().min(1, "containerRequired").max(MAX_CONTAINER, "containerTooLong").regex(CONTAINER, "containerInvalid"),
  require_healthy: z.boolean(),
});

type DockerConfig = z.infer<typeof configSchema>;

function newConfig(): DockerConfig {
  return { container: "", require_healthy: false };
}

function fromConfig(config: Record<string, unknown>): DockerConfig {
  return {
    container: typeof config.container === "string" ? config.container : "",
    require_healthy: config.require_healthy === true,
  };
}

function toConfig(v: DockerConfig): Record<string, unknown> {
  return { container: v.container.trim(), require_healthy: v.require_healthy };
}

// The containers the agent at location last reported, or null while they
// load, for this server, and when they can't be read.
function useContainers(location: string): AgentContainers | null {
  const [read, setRead] = useState<{ location: string; containers: AgentContainers } | null>(null);

  useEffect(() => {
    if (location === MASTER) return;
    let current = true;
    getAgentContainers(Number(location)).then(
      (containers) => current && setRead({ location, containers }),
      () => {},
    );
    return () => {
      current = false;
    };
  }, [location]);

  return read?.location === location ? read.containers : null;
}

function DockerFields() {
  const t = useTranslations("DockerMonitor");
  // An agent-only type runs from exactly one location.
  const location = useWatch<{ locations: string[] }, "locations">({ name: "locations" })[0] ?? MASTER;
  const containers = useContainers(location);
  const names = containers?.names ?? [];

  let listed = "";
  if (containers?.error) listed = t("containersError", { error: containers.error });
  else if (containers?.names === null) listed = t("containersNotReported");
  else if (containers) listed = names.length > 0 ? t("containersListed", { count: names.length }) : t("containersNone");

  return (
    <FieldGroup>
      <TextInputField
        name="config.container"
        label={t("container")}
        description={listed ? `${t("containerDescription")} ${listed}` : t("containerDescription")}
        placeholder="web"
        suggestions={names}
      />
      <SwitchField name="config.require_healthy" label={t("requireHealthy")} description={t("requireHealthyDescription")} />
    </FieldGroup>
  );
}

export const docker: MonitorTypeDef<DockerConfig> = {
  type: "docker",
  icon: ContainerIcon,
  agentOnly: true,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["container", "require_healthy"],
  Fields: DockerFields,
  target: (config) => (typeof config.container === "string" ? config.container : ""),
};
