import { describe, expect, it } from "vitest";

import { agentForLocation, dockerCommand, installCommand, kubernetesCommand, MASTER, shellWord, type Enrollment } from "./agents";

const ENROLLMENT: Enrollment = {
  token: "tok_AbC-123.x",
  expires_at: "2026-12-12T10:00:00Z",
  master_url: "https://status.example.com",
};

describe("shellWord", () => {
  it("keeps plain words as they are", () => {
    expect(shellWord("https://status.example.com:8443/base_path-1.x")).toBe("https://status.example.com:8443/base_path-1.x");
  });

  it("quotes anything else, including single quotes inside", () => {
    expect(shellWord("https://example.com/?a=1&b=2")).toBe("'https://example.com/?a=1&b=2'");
    expect(shellWord("it's")).toBe(`'it'\\''s'`);
  });
});

describe("agent commands", () => {
  it("installs, enrolls and starts the service with the install script", () => {
    expect(installCommand(ENROLLMENT)).toBe(
      "curl -fsSL https://github.com/DanericNetwork/Statusly/releases/latest/download/install-agent.sh | sh -s -- --master https://status.example.com --token tok_AbC-123.x",
    );
  });

  it("fetches the compose file, enrolls into its volume, then starts it with Docker", () => {
    expect(dockerCommand(ENROLLMENT).split("\n")).toEqual([
      "mkdir -p statusly-agent && cd statusly-agent",
      "curl -fsSLo compose.yml https://github.com/DanericNetwork/Statusly/releases/latest/download/agent-compose.yml",
      "docker compose run --rm statusly-agent agent enroll --master https://status.example.com --token tok_AbC-123.x",
      "docker compose up -d",
    ]);
  });

  it("installs or upgrades the agent's Helm chart", () => {
    expect(kubernetesCommand(ENROLLMENT)).toContain("oci://ghcr.io/danericnetwork/charts/statusly-agent");
    expect(kubernetesCommand(ENROLLMENT)).toContain("--set-string masterUrl=https://status.example.com");
    expect(kubernetesCommand(ENROLLMENT)).toMatch(/--set-string token=tok_AbC-123\.x$/);
  });

  it("quotes a master URL with unusual characters", () => {
    expect(installCommand({ ...ENROLLMENT, master_url: "https://example.com/status page" })).toContain(
      "--master 'https://example.com/status page' --token",
    );
  });
});

describe("agentForLocation", () => {
  const agents = [
    { id: 4, name: "Amsterdam" },
    { id: 14, name: "Berlin" },
  ];

  it("finds the agent by its id", () => {
    expect(agentForLocation("14", agents)?.name).toBe("Berlin");
  });

  it("has none for this server or an agent the list doesn't have", () => {
    expect(agentForLocation(MASTER, agents)).toBeUndefined();
    expect(agentForLocation("9", agents)).toBeUndefined();
  });
});
