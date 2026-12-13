// The agents API. An agent is another server that runs checks. Admins add
// one by name and get a one-time enrollment token; the agent trades it for
// its own credential. Revoking deletes the agent, and its credential stops
// working at once; its monitors move to this server. The admin routes need
// an admin session, and writes also send the CSRF token. GET /api/agents,
// the agents' names and states, is open to every signed-in user.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

export type AgentStatus = "pending" | "online" | "offline";

// The place a monitor runs from: "master" is this server, anything else an
// agent's id as a decimal string.
export const MASTER = "master";

// An agent as GET /api/agents gives it to every user, to name the places
// monitors run from. host_monitor_id and host_status are the monitor that
// checks the agent's host from outside and its status; null when the agent
// isn't "publicly reachable" (left out by places that only name agents).
export type AgentSummary = Pick<Agent, "id" | "name" | "status" | "last_seen_at"> & {
  host_monitor_id?: number | null;
  host_status?: string | null;
};

// How a "publicly reachable" agent's host is checked from outside: a ping
// or a TCP port on `address`, or an HTTP URL that answers `expected_status`.
// It runs from `locations` (MASTER and other agents) as a monitor of its
// own (monitor_id), whose status is `status`. The agent opens no port: the
// check targets the host or a service on it.
export type HostCheckMethod = "ping" | "tcp" | "http";

export type HostCheck = {
  monitor_id: number;
  method: HostCheckMethod;
  address: string;
  port?: number;
  url?: string;
  expected_status?: number;
  locations: string[];
  status: string;
  status_since: string;
};

export type HostCheckInput = Pick<HostCheck, "method" | "address" | "port" | "url" | "expected_status" | "locations">;

// What the check of an offline agent's host answered for this offline
// spell; "" while the agent is online or has no check.
export type HostProbe = "" | "pending" | "reachable" | "unreachable" | "unknown";

// What the host check says now, for the badges next to an agent's status:
// null when there is no check, or its monitor has no say (paused, say).
export type Reachability = "checking" | "reachable" | "unreachable";

export function reachability(hostStatus: string | null | undefined, probe: HostProbe = ""): Reachability | null {
  if (probe === "pending") return "checking";
  switch (hostStatus) {
    case "up":
    case "degraded":
      return "reachable";
    case "down":
      return "unreachable";
    case "pending":
      return "checking";
    default:
      return null;
  }
}

export type Agent = {
  id: number;
  name: string;
  status: AgentStatus;
  // The agent that runs next to the master, from its compose file. The
  // master enrolls it itself, so it has no enrollment tokens to hand out,
  // and no local alerts: it goes down with the master.
  builtin: boolean;
  enrolled_at: string | null;
  last_seen_at: string | null;
  // Reported by the agent; "" until it has enrolled.
  version: string;
  hostname: string;
  os: string;
  arch: string;
  last_ip: string | null;
  allow_local_alerts: boolean;
  local_alert_channel_ids: number[];
  // When the open enrollment token expires; null when none is open (never
  // issued, already used, or replaced).
  enrollment_expires_at: string | null;
  created_at: string;
  updated_at: string;
  // null while the agent isn't "publicly reachable".
  host_check: HostCheck | null;
  host_probe: HostProbe;
  // After a move: when this (old) server told the agent the new address,
  // null before.
  moved_told_at: string | null;
  // After a restore on this (new) server, in the last 30 days: whether the
  // agent called here since; null otherwise.
  reconnected: boolean | null;
};

// An enrollment token is in exactly one answer; the backend keeps only its
// hash. master_url is the site's public URL, for the agent to call.
export type Enrollment = { token: string; expires_at: string; master_url: string };

export type WithEnrollment = { agent: Agent; enrollment: Enrollment };

export const MAX_AGENT_NAME_LENGTH = 100;

export const agentNameSchema = z.object({
  name: z.string().trim().min(1, "agentNameRequired").max(MAX_AGENT_NAME_LENGTH, "agentNameTooLong"),
});

export type AgentName = z.infer<typeof agentNameSchema>;

// host_check null turns the check off; an object turns it on or changes it.
export type AgentPatch = Partial<Pick<Agent, "name" | "allow_local_alerts" | "local_alert_channel_ids">> & {
  host_check?: HostCheckInput | null;
};

// One entry of an agent's history: it came online or went offline, or the
// check of its host answered when it went offline, with that check's
// message.
export type AgentEventKind = "online" | "offline" | "host_reachable" | "host_unreachable" | "host_unknown";

export type AgentEvent = { id: number; kind: AgentEventKind; at: string; message: string };

// The newest first, at most 50. Open to every signed-in user; 404 for an
// agent that is gone.
export async function listAgentEvents(id: Agent["id"]): Promise<AgentEvent[]> {
  return (await request<{ events: AgentEvent[] }>("GET", `/api/agents/${encodeURIComponent(id)}/events`)).events;
}

function agentUrl(id: Agent["id"]) {
  return `/api/admin/agents/${encodeURIComponent(id)}`;
}

// Sorted by name.
// Whether this master runs a built-in agent (available), and whether an
// admin revoked it (removed): the master then doesn't make it again until
// it is added back.
export type BuiltinState = { available: boolean; removed: boolean };

export type AgentList = { agents: Agent[]; builtin: BuiltinState };

export async function listAgents(): Promise<AgentList> {
  const answer = await request<{ agents: Agent[]; builtin?: BuiltinState }>("GET", "/api/admin/agents");
  return { agents: answer.agents, builtin: answer.builtin ?? { available: false, removed: false } };
}

// Adds the built-in agent back after it was revoked. It starts pending,
// and enrolls on its own within seconds.
export async function restoreBuiltinAgent(): Promise<Agent> {
  return (await change<{ agent: Agent }>("POST", "/api/admin/agents/builtin")).agent;
}

// Sorted by name.
export async function listAgentSummaries(): Promise<AgentSummary[]> {
  return (await request<{ agents: AgentSummary[] }>("GET", "/api/agents")).agents;
}

// The agent a location names, if it is in the list. Undefined for this
// server and for an agent the list doesn't have.
export function agentForLocation<T extends Pick<Agent, "id">>(location: string, agents: readonly T[]): T | undefined {
  if (location === MASTER) return undefined;
  return agents.find((a) => String(a.id) === location);
}

// Orders locations as the backend keeps them: MASTER first, then agents by
// id.
export function compareLocations(a: string, b: string): number {
  const rank = (l: string) => (l === MASTER ? -1 : Number(l));
  return rank(a) - rank(b);
}

// The Docker containers on an agent's host, by name, as the agent last
// reported them with its polls: names is null until it reports, and error
// says why it couldn't list them (no access to the Docker socket, say).
export type AgentContainers = { names: string[] | null; error: string };

// Open to every signed-in user, like the agent's name; 404 for an agent
// that is gone.
export function getAgentContainers(id: Agent["id"]): Promise<AgentContainers> {
  return request<AgentContainers>("GET", `/api/agents/${encodeURIComponent(id)}/containers`);
}

// A 409 has "code": "name_taken"; a 422 has `fields`.
export function createAgent(name: string): Promise<WithEnrollment> {
  return change<WithEnrollment>("POST", "/api/admin/agents", { name });
}

// Same refusals as createAgent, and 404 for an agent that is gone.
export async function updateAgent(id: Agent["id"], patch: AgentPatch): Promise<Agent> {
  return (await change<{ agent: Agent }>("PATCH", agentUrl(id), patch)).agent;
}

// Revokes the agent: it is removed and its next request is refused.
export async function deleteAgent(id: Agent["id"]): Promise<void> {
  await change<unknown>("DELETE", agentUrl(id));
}

// Replaces any open token with a new one, valid for 24 hours. An enrolled
// agent that enrolls again with it gets a new credential, and the old
// install stops working.
export function newEnrollmentToken(id: Agent["id"]): Promise<WithEnrollment> {
  return change<WithEnrollment>("POST", `${agentUrl(id)}/enrollment-token`);
}

// The newest release's files: `make agent-binaries` writes them, the release
// workflow attaches them.
const RELEASE = "https://github.com/DanericNetwork/Statusly/releases/latest/download";

// Where the release workflow pushes the Helm charts.
const AGENT_CHART = "oci://ghcr.io/danericnetwork/charts/statusly-agent";

// A word for a POSIX shell: as it is when it is plain, else in single quotes.
export function shellWord(value: string): string {
  if (/^[A-Za-z0-9:/._-]+$/.test(value)) return value;
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

function enrollFlags(enrollment: Enrollment) {
  return `--master ${shellWord(enrollment.master_url)} --token ${shellWord(enrollment.token)}`;
}

// Installs the binary as a systemd service, enrolls and starts it
// (scripts/install-agent.sh). The script calls sudo when it isn't root.
export function installCommand(enrollment: Enrollment): string {
  return `curl -fsSL ${RELEASE}/install-agent.sh | sh -s -- ${enrollFlags(enrollment)}`;
}

// Fetches the compose file (deploy/agent/compose.yml) into a directory of
// its own, enrolls into its volume, then starts the agent.
export function dockerCommand(enrollment: Enrollment): string {
  return [
    "mkdir -p statusly-agent && cd statusly-agent",
    `curl -fsSLo compose.yml ${RELEASE}/agent-compose.yml`,
    `docker compose run --rm statusly-agent agent enroll ${enrollFlags(enrollment)}`,
    "docker compose up -d",
  ].join("\n");
}

// Installs the agent's Helm chart (deploy/helm/statusly-agent), or gives an
// installed one its new token and keeps its other values. One release is one
// agent. --set-string, so Helm never reads a token as a number.
export function kubernetesCommand(enrollment: Enrollment): string {
  return [
    `helm upgrade --install statusly-agent ${AGENT_CHART} \\`,
    "  --namespace statusly-agent --create-namespace --reset-then-reuse-values \\",
    `  --set-string masterUrl=${shellWord(enrollment.master_url)} \\`,
    `  --set-string token=${shellWord(enrollment.token)}`,
  ].join("\n");
}
