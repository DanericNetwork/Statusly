// The update check (internal/updates, admin routes): the version this
// server runs, the newest release on GitHub with the notes of every release
// since, and the agents that run an older version than they should. The
// master asks GitHub at most every few hours, and never with the
// update_check setting off. Admins only; "check now" also sends the CSRF
// token.

import { request } from "./api";
import { change } from "./session";

export type Release = {
  tag: string;
  name: string;
  // Markdown, as written on GitHub.
  notes: string;
  url: string;
  published_at: string;
  prerelease: boolean;
};

export type AgentVersion = {
  id: number;
  name: string;
  status: "pending" | "online" | "offline";
  builtin: boolean;
  // "" until the agent enrolls.
  version: string;
  outdated: boolean;
};

export type UpdateStatus = {
  // "dev" for a build that isn't a release; current_release says which.
  current: string;
  current_release: boolean;
  check_enabled: boolean;
  // The newest full release; null before a check worked.
  latest: Release | null;
  update_available: boolean;
  checked_at: string | null;
  // Why the last check failed; "" when it worked.
  check_error: string;
  // Every full release newer than current, newest first.
  changelog: Release[];
  // The version agents should run: the newest of latest and current.
  target: string;
  agents: AgentVersion[];
  outdated_agents: number;
  repo_url: string;
};

export const UPDATES_URL = "/api/admin/updates";

export function getUpdates(): Promise<UpdateStatus> {
  return request<UpdateStatus>("GET", UPDATES_URL);
}

export function checkForUpdates(): Promise<UpdateStatus> {
  return change<UpdateStatus>("POST", `${UPDATES_URL}/check`);
}

// Something for an admin to do: a new release, or agents behind.
export function needsAttention(status: UpdateStatus): boolean {
  return status.update_available || status.outdated_agents > 0;
}

const RELEASES = "https://github.com/DanericNetwork/Statusly/releases";

// The update commands, as docs/deploy.md gives them. The master first,
// then the agents.
export const MASTER_COMMAND = "cd ~/statusly\ngit pull && docker compose pull && docker compose up -d";

// The install script without --master and --token updates an installed
// agent to the newest full release and restarts it.
export const AGENT_LINUX_COMMAND = `curl -fsSL ${RELEASES}/latest/download/install-agent.sh | sh`;

// In the agent's directory, next to its compose.yml.
export const AGENT_DOCKER_COMMAND = "docker compose pull && docker compose up -d";

// The Helm releases, under the names docs/kubernetes.md gives them. Without
// --version they go to the newest full release.
export const KUBERNETES_COMMAND = [
  "helm upgrade statusly oci://ghcr.io/danericnetwork/charts/statusly -n statusly --reset-then-reuse-values",
  "helm upgrade statusly-agent oci://ghcr.io/danericnetwork/charts/statusly-agent -n statusly-agent --reset-then-reuse-values",
].join("\n");

// GitHub's generated release notes end lines with bare URLs ("by @me in
// https://github.com/…/pull/63"), which GitHub links but plain Markdown
// doesn't. linkifyNotes links them as GitHub shows them: a pull request or
// issue as #63, a compare as v0.1.0...v0.2.0, anything else as the URL.
// URLs already in a link or in code stay as they are.
export function linkifyNotes(markdown: string): string {
  return markdown
    .split(/(```[\s\S]*?```|`[^`\n]*`)/)
    .map((part, i) => (i % 2 === 1 ? part : part.replace(BARE_URL, (_, before: string, url: string) => before + linkFor(url))))
    .join("");
}

// A URL after a space or "(" (not a link's "](") that ends before
// punctuation that more likely ends the sentence.
const BARE_URL = /(^|\s|(?<!\])\()(https?:\/\/[^\s<>()]+[^\s<>().,;:!?'"])/g;

function linkFor(url: string): string {
  const pull = /^https:\/\/github\.com\/[^/]+\/[^/]+\/(?:pull|issues)\/(\d+)$/.exec(url);
  if (pull) return `[#${pull[1]}](${url})`;
  const compare = /^https:\/\/github\.com\/[^/]+\/[^/]+\/compare\/([^/]+)$/.exec(url);
  if (compare) return `[${compare[1]}](${url})`;
  return `<${url}>`;
}
