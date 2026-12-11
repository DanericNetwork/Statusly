import { describe, expect, it } from "vitest";

import { agentForLocation, binaryCommand, dockerCommand, MASTER, shellWord, type Enrollment } from "./agents";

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
  it("enrolls into the volume, then runs from it with Docker", () => {
    const [enroll, run] = dockerCommand(ENROLLMENT).split("\n");
    expect(enroll).toBe(
      "docker run --rm -v statusly-agent:/var/lib/statusly-agent ghcr.io/danericnetwork/statusly-backend:latest agent enroll --master https://status.example.com --token tok_AbC-123.x",
    );
    expect(run).toBe(
      "docker run -d --name statusly-agent --restart unless-stopped -v statusly-agent:/var/lib/statusly-agent ghcr.io/danericnetwork/statusly-backend:latest agent run",
    );
  });

  it("enrolls, then runs with the binary", () => {
    expect(binaryCommand(ENROLLMENT).split("\n")).toEqual([
      "statusly agent enroll --master https://status.example.com --token tok_AbC-123.x",
      "statusly agent run",
    ]);
  });

  it("quotes a master URL with unusual characters", () => {
    expect(binaryCommand({ ...ENROLLMENT, master_url: "https://example.com/status page" })).toContain(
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
