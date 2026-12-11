// The admin agents API (admin routes). An agent is another server that runs
// checks. Admins add one by name and get a one-time enrollment token; the
// agent trades it for its own credential. Revoking deletes the agent, and its
// credential stops working at once. Reads need an admin session; writes also
// send the CSRF token.

import { z } from "zod";

import { request } from "./api";
import { change } from "./session";

export type AgentStatus = "pending" | "online" | "offline";

export type Agent = {
  id: number;
  name: string;
  status: AgentStatus;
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

export type AgentPatch = Partial<Pick<Agent, "name" | "allow_local_alerts" | "local_alert_channel_ids">>;

function agentUrl(id: Agent["id"]) {
  return `/api/admin/agents/${encodeURIComponent(id)}`;
}

// Sorted by name.
export async function listAgents(): Promise<Agent[]> {
  return (await request<{ agents: Agent[] }>("GET", "/api/admin/agents")).agents;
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

const IMAGE = "ghcr.io/danericnetwork/statusly-backend:latest";
const VOLUME = "statusly-agent:/var/lib/statusly-agent";

// A word for a POSIX shell: as it is when it is plain, else in single quotes.
export function shellWord(value: string): string {
  if (/^[A-Za-z0-9:/._-]+$/.test(value)) return value;
  return `'${value.replaceAll("'", `'\\''`)}'`;
}

function enrollArgs(enrollment: Enrollment) {
  return `agent enroll --master ${shellWord(enrollment.master_url)} --token ${shellWord(enrollment.token)}`;
}

// Enrolls once into a named volume, then runs the agent from it.
export function dockerCommand(enrollment: Enrollment): string {
  return [
    `docker run --rm -v ${VOLUME} ${IMAGE} ${enrollArgs(enrollment)}`,
    `docker run -d --name statusly-agent --restart unless-stopped -v ${VOLUME} ${IMAGE} agent run`,
  ].join("\n");
}

export function binaryCommand(enrollment: Enrollment): string {
  return [`statusly ${enrollArgs(enrollment)}`, "statusly agent run"].join("\n");
}
