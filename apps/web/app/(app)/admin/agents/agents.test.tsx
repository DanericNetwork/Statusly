import { act, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Agent } from "@/lib/agents";
import { resetCsrfToken } from "@/lib/session";
import { FakeEventSource } from "@/test/fake-event-source";
import { renderWithProviders } from "@/test/render";

import { Agents } from "./agents";
import { pickOption } from "@/test/select";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const PENDING: Omit<Agent, "id" | "name"> = {
  status: "pending",
  builtin: false,
  enrolled_at: null,
  last_seen_at: null,
  version: "",
  hostname: "",
  os: "",
  arch: "",
  last_ip: null,
  allow_local_alerts: false,
  local_alert_channel_ids: [],
  enrollment_expires_at: "2099-01-01T10:00:00Z",
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
  host_check: null,
  host_probe: "",
  moved_told_at: null,
  reconnected: null,
};

const AMSTERDAM: Agent = {
  ...PENDING,
  id: 1,
  name: "Amsterdam",
  status: "online",
  enrolled_at: "2026-12-02T10:00:00Z",
  last_seen_at: "2026-12-10T10:00:00Z",
  version: "1.4.2",
  hostname: "ams-1",
  os: "linux",
  arch: "amd64",
  last_ip: "192.0.2.10",
  enrollment_expires_at: null,
};
const BERLIN: Agent = { ...PENDING, id: 2, name: "Berlin" };
const CORK: Agent = { ...PENDING, id: 3, name: "Cork", enrollment_expires_at: "2020-01-01T10:00:00Z" };
const MASTER_SERVER: Agent = { ...AMSTERDAM, id: 5, name: "Master server", builtin: true, hostname: "vps-1" };

const ENROLLMENT = { token: "tok_secret-123", expires_at: "2099-01-01T10:00:00Z", master_url: "https://status.example.com" };

const CHANNELS = [
  { id: 1, name: "Ops mail", type: "email", config: {}, is_default: true, enabled: true },
  { id: 2, name: "Pager", type: "telegram", config: {}, is_default: false, enabled: true },
  { id: 3, name: "Old hook", type: "webhook", config: {}, is_default: false, enabled: false },
].map((c) => ({ ...c, created_at: "2026-12-01T10:00:00Z", updated_at: "2026-12-01T10:00:00Z" }));

type Call = { method: string; url: string; body: unknown; headers: Record<string, string> };

function mockBackend(load: { status: number; body: unknown } = { status: 200, body: { agents: [AMSTERDAM, BERLIN, CORK] } }) {
  const calls: Call[] = [];
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}): Promise<Response> => {
    const method = init.method ?? "GET";
    const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
    calls.push({ method, url, body, headers: init.headers as Record<string, string> });
    const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
    if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
    if (method === "GET" && url === "/api/admin/agents") return json(load.status, load.body);
    if (method === "POST" && url === "/api/admin/agents") {
      const { name } = body as { name: string };
      if (name === "Berlin") return json(409, { error: "An agent with this name already exists.", code: "name_taken" });
      return json(201, { agent: { ...PENDING, id: 4, name }, enrollment: ENROLLMENT });
    }
    if (method === "POST" && url === "/api/admin/agents/1/enrollment-token") {
      return json(200, { agent: { ...AMSTERDAM, enrollment_expires_at: ENROLLMENT.expires_at }, enrollment: ENROLLMENT });
    }
    if (method === "DELETE" && (url === "/api/admin/agents/2" || url === "/api/admin/agents/5")) {
      return new Response(null, { status: 204 });
    }
    if (method === "POST" && url === "/api/admin/agents/builtin") {
      return json(201, { agent: { ...MASTER_SERVER, id: 6, status: "pending", enrolled_at: null } });
    }
    if (method === "GET" && url === "/api/notifications/channels") return json(200, { channels: CHANNELS });
    if (method === "PATCH" && url === "/api/admin/agents/1") {
      const { host_check } = body as { host_check: Record<string, unknown> | null };
      if (host_check?.address === "bad host") {
        return json(422, { error: "Check the highlighted fields.", fields: { "host_check.address": "Enter a host name or an IP address." } });
      }
      const check = host_check && { ...host_check, monitor_id: 9, status: "pending", status_since: "2026-12-10T10:00:00Z" };
      return json(200, { agent: { ...AMSTERDAM, host_check: check } });
    }
    if (method === "GET" && url === "/api/agents/1/events") {
      return json(200, {
        events: [
          { id: 3, kind: "host_unreachable", at: "2026-12-10T09:01:00Z", message: "connection refused" },
          { id: 2, kind: "offline", at: "2026-12-10T09:00:00Z", message: "" },
        ],
      });
    }
    if (method === "PATCH" && url === "/api/admin/agents/2") {
      const patch = body as Partial<Agent>;
      // Channel 3 stands for one deleted meanwhile.
      if (patch.local_alert_channel_ids?.includes(3)) {
        return json(422, { error: "Invalid input.", fields: { local_alert_channel_ids: "Channel 3 doesn't exist." } });
      }
      return json(200, { agent: { ...BERLIN, ...patch } });
    }
    return json(404, { error: "Not found." });
  });
  vi.stubGlobal("fetch", fetchMock);
  return { calls, fetchMock };
}

function row(name: string) {
  return screen.getByRole("row", { name: new RegExp(name) });
}

beforeEach(() => {
  resetCsrfToken();
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
});
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("Agents", () => {
  it("lists every agent with its state and machine", async () => {
    mockBackend();
    renderWithProviders(<Agents />);

    await screen.findByText("Amsterdam");
    const amsterdam = row("Amsterdam");
    expect(within(amsterdam).getByText("Online")).toBeInTheDocument();
    expect(within(amsterdam).getByText("1.4.2")).toBeInTheDocument();
    expect(within(amsterdam).getByText("ams-1")).toBeInTheDocument();
    expect(within(amsterdam).getByText("linux/amd64")).toBeInTheDocument();

    const berlin = row("Berlin");
    expect(within(berlin).getByText("Pending")).toBeInTheDocument();
    expect(within(berlin).getByText(/^Waiting for enrollment/)).toBeInTheDocument();
    expect(within(berlin).getByText("Never")).toBeInTheDocument();
    expect(within(row("Cork")).getByText("The enrollment token has expired.")).toBeInTheDocument();
  });

  it("shows an agent going offline or coming back online as it happens", async () => {
    const { calls } = mockBackend();
    renderWithProviders(<Agents />);
    await screen.findByText("Amsterdam");

    const source = FakeEventSource.latest();
    const send = (agent_id: number, name: string, from: string, to: string) =>
      act(() => source.send("agent_state", JSON.stringify({ agent_id, name, from, to, at: new Date().toISOString() })));

    send(1, "Amsterdam", "online", "offline");
    expect(within(row("Amsterdam")).getByText("Offline")).toBeInTheDocument();
    // It was last seen before it went offline.
    expect(within(row("Amsterdam")).queryByText("now")).not.toBeInTheDocument();

    send(2, "Berlin", "pending", "online");
    expect(within(row("Berlin")).getByText("Online")).toBeInTheDocument();
    expect(within(row("Berlin")).getByText("now")).toBeInTheDocument();

    // Each (re)connect reads the list again, for the changes missed meanwhile.
    const before = calls.length;
    act(() => source.open());
    await waitFor(() => expect(calls.slice(before)).toContainEqual(expect.objectContaining({ method: "GET", url: "/api/admin/agents" })));
  });

  it("adds an agent and shows its token and commands once", async () => {
    const { calls } = mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Add agent" }));
    const dialog = await screen.findByRole("dialog", { name: "Add agent" });
    await user.type(within(dialog).getByLabelText("Name"), "  Dublin ");
    await user.click(within(dialog).getByRole("button", { name: "Add agent" }));

    const shown = await screen.findByRole("dialog", { name: "Enroll Dublin" });
    expect(within(shown).getByLabelText("Enrollment token")).toHaveValue("tok_secret-123");
    const install = within(shown).getByLabelText<HTMLTextAreaElement>("Install command");
    expect(install.value).toContain("--master https://status.example.com --token tok_secret-123");
    const post = calls.find((c) => c.method === "POST" && c.url === "/api/admin/agents");
    expect(post?.body).toEqual({ name: "Dublin" });
    expect(post?.headers["X-CSRF-Token"]).toBe("csrf");

    await user.click(within(shown).getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.queryByDisplayValue("tok_secret-123")).not.toBeInTheDocument();
    expect(within(row("Dublin")).getByText("Pending")).toBeInTheDocument();
  });

  it("shows a taken name on the name field", async () => {
    mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Add agent" }));
    const dialog = await screen.findByRole("dialog", { name: "Add agent" });
    await user.type(within(dialog).getByLabelText("Name"), "Berlin");
    await user.click(within(dialog).getByRole("button", { name: "Add agent" }));

    expect(await within(dialog).findByText("An agent with this name already exists.")).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: /^Enroll/ })).not.toBeInTheDocument();
  });

  it("asks before a new token for an enrolled agent", async () => {
    const { calls } = mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Actions for Amsterdam" }));
    await user.click(await screen.findByRole("menuitem", { name: "New enrollment token" }));
    const confirm = await screen.findByRole("alertdialog", { name: "New enrollment token for Amsterdam?" });
    expect(calls.some((c) => c.url.endsWith("/enrollment-token"))).toBe(false);
    await user.click(within(confirm).getByRole("button", { name: "New enrollment token" }));

    const shown = await screen.findByRole("dialog", { name: "Enroll Amsterdam" });
    expect(within(shown).getByLabelText("Enrollment token")).toHaveValue("tok_secret-123");
    expect(calls.some((c) => c.method === "POST" && c.url === "/api/admin/agents/1/enrollment-token")).toBe(true);
  });

  it("asks before revoking, then removes the agent", async () => {
    const { calls } = mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Actions for Berlin" }));
    await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Revoke Berlin?" });
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    await user.click(within(confirm).getByRole("button", { name: "Revoke" }));

    await waitFor(() => expect(screen.queryByText("Berlin")).not.toBeInTheDocument());
    expect(calls.find((c) => c.method === "DELETE")?.url).toBe("/api/admin/agents/2");
    expect(toastSuccess).toHaveBeenCalledWith("Berlin is revoked.");
  });

  it("turns on local alerts with the channels picked", async () => {
    const { calls } = mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Actions for Berlin" }));
    await user.click(await screen.findByRole("menuitem", { name: "Local alerts" }));
    const dialog = await screen.findByRole("dialog", { name: "Local alerts for Berlin" });
    expect(within(dialog).getByText("Secrets are copied to the agent's server")).toBeInTheDocument();
    expect(within(dialog).getByRole("checkbox", { name: /^Old hook.*Off/ })).toBeInTheDocument();

    await user.click(within(dialog).getByRole("switch", { name: "Send alerts from the agent" }));
    await user.click(await within(dialog).findByRole("checkbox", { name: /^Pager/ }));
    await user.click(within(dialog).getByRole("checkbox", { name: /^Ops mail/ }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const patch = calls.find((c) => c.method === "PATCH");
    expect(patch?.url).toBe("/api/admin/agents/2");
    expect(patch?.body).toEqual({ allow_local_alerts: true, local_alert_channel_ids: [2, 1] });
    expect(toastSuccess).toHaveBeenCalledWith("Local alerts for Berlin are saved.");
    expect(within(row("Berlin")).getByText("Local alerts")).toBeInTheDocument();
    expect(within(row("Amsterdam")).queryByText("Local alerts")).not.toBeInTheDocument();
  });

  it("won't turn on local alerts without a channel", async () => {
    const { calls } = mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Actions for Berlin" }));
    await user.click(await screen.findByRole("menuitem", { name: "Local alerts" }));
    const dialog = await screen.findByRole("dialog", { name: "Local alerts for Berlin" });
    await within(dialog).findByRole("checkbox", { name: /^Pager/ });
    await user.click(within(dialog).getByRole("switch", { name: "Send alerts from the agent" }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText("Pick at least one channel, or turn local alerts off.")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "PATCH")).toBe(false);
  });

  it("shows a refused channel on the channel list", async () => {
    mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Actions for Berlin" }));
    await user.click(await screen.findByRole("menuitem", { name: "Local alerts" }));
    const dialog = await screen.findByRole("dialog", { name: "Local alerts for Berlin" });
    await user.click(within(dialog).getByRole("switch", { name: "Send alerts from the agent" }));
    await user.click(await within(dialog).findByRole("checkbox", { name: /^Old hook/ }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText("Channel 3 doesn't exist.")).toBeInTheDocument();
    expect(toastSuccess).not.toHaveBeenCalled();
    expect(toastError).not.toHaveBeenCalled();
  });

  it("turns on the host check from this server and another agent", async () => {
    const { calls } = mockBackend({
      status: 200,
      body: { agents: [AMSTERDAM, { ...BERLIN, status: "online", enrolled_at: "2026-12-02T10:00:00Z" }, CORK] },
    });
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Actions for Amsterdam" }));
    await user.click(await screen.findByRole("menuitem", { name: "Publicly reachable" }));
    const dialog = await screen.findByRole("dialog", { name: "Publicly reachable: Amsterdam" });
    await user.click(within(dialog).getByRole("switch", { name: "Publicly reachable" }));
    // It starts from the address the agent calls from.
    expect(within(dialog).getByRole("textbox", { name: "Address" })).toHaveValue("192.0.2.10");
    // An agent can't check its own host, and a pending one checks nothing.
    expect(within(dialog).queryByRole("checkbox", { name: "Amsterdam" })).not.toBeInTheDocument();
    expect(within(dialog).queryByRole("checkbox", { name: "Cork" })).not.toBeInTheDocument();

    await pickOption(user, within(dialog).getByRole("combobox", { name: "Check" }), "TCP port");
    await user.click(within(dialog).getByRole("checkbox", { name: "Berlin" }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const patch = calls.find((c) => c.method === "PATCH");
    expect(patch?.url).toBe("/api/admin/agents/1");
    expect(patch?.body).toEqual({
      host_check: { method: "tcp", address: "192.0.2.10", port: 22, locations: ["master", "2"] },
    });
    expect(toastSuccess).toHaveBeenCalledWith("The host check of Amsterdam is saved.");
    expect(within(row("Amsterdam")).getByText("Checking host")).toBeInTheDocument();
  });

  it("shows a refused host address on its field", async () => {
    mockBackend();
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Actions for Amsterdam" }));
    await user.click(await screen.findByRole("menuitem", { name: "Publicly reachable" }));
    const dialog = await screen.findByRole("dialog", { name: "Publicly reachable: Amsterdam" });
    await user.click(within(dialog).getByRole("switch", { name: "Publicly reachable" }));
    const address = within(dialog).getByRole("textbox", { name: "Address" });
    await user.clear(address);
    await user.type(address, "bad host");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    expect(await within(dialog).findByText("Enter a host name or an IP address.")).toBeInTheDocument();
  });

  it("shows whether an offline agent's host is reachable, and the agent's history", async () => {
    mockBackend({
      status: 200,
      body: {
        agents: [
          {
            ...AMSTERDAM,
            status: "offline",
            host_probe: "unreachable",
            host_check: {
              monitor_id: 9,
              method: "ping",
              address: "192.0.2.10",
              locations: ["master"],
              status: "down",
              status_since: "2026-12-10T09:01:00Z",
            },
          },
        ],
      },
    });
    const { user } = renderWithProviders(<Agents />);

    expect(await within(await screen.findByRole("row", { name: /Amsterdam/ })).findByText("Host unreachable")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Actions for Amsterdam" }));
    await user.click(await screen.findByRole("menuitem", { name: "History" }));
    const dialog = await screen.findByRole("dialog", { name: "History: Amsterdam" });
    expect(await within(dialog).findByText("Host unreachable: the server is probably down")).toBeInTheDocument();
    expect(within(dialog).getByText(/connection refused/)).toBeInTheDocument();
    expect(within(dialog).getByText("Agent offline")).toBeInTheDocument();
  });

  it("shows which agents were told about a move, and which reconnected after one", async () => {
    mockBackend({
      status: 200,
      body: {
        agents: [
          { ...AMSTERDAM, moved_told_at: "2026-12-10T10:00:00Z", reconnected: true },
          { ...BERLIN, status: "offline", enrolled_at: "2026-12-02T10:00:00Z", reconnected: false },
        ],
      },
    });
    renderWithProviders(<Agents />);
    await screen.findByText("Amsterdam");

    expect(within(row("Amsterdam")).getByText("Told about the move")).toBeInTheDocument();
    expect(within(row("Amsterdam")).getByText("Reconnected")).toBeInTheDocument();
    expect(within(row("Berlin")).getByText("Not reconnected yet")).toBeInTheDocument();
    expect(within(row("Berlin")).queryByText("Told about the move")).not.toBeInTheDocument();

    // Coming online is reconnecting.
    act(() =>
      FakeEventSource.latest().send(
        "agent_state",
        JSON.stringify({ agent_id: 2, name: "Berlin", from: "offline", to: "online", at: new Date().toISOString() }),
      ),
    );
    expect(within(row("Berlin")).getByText("Reconnected")).toBeInTheDocument();
  });

  it("marks the built-in agent, which the master enrolls itself, and adds it back after a revoke", async () => {
    const { calls } = mockBackend({
      status: 200,
      body: { agents: [AMSTERDAM, MASTER_SERVER], builtin: { available: true, removed: false } },
    });
    const { user } = renderWithProviders(<Agents />);

    await screen.findByText("Master server");
    expect(within(row("Master server")).getByText("Built-in")).toBeInTheDocument();
    expect(within(row("Amsterdam")).queryByText("Built-in")).not.toBeInTheDocument();
    expect(screen.queryByText("The built-in agent is off")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Actions for Master server" }));
    expect(await screen.findByRole("menuitem", { name: "Rename" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "New enrollment token" })).not.toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Local alerts" })).not.toBeInTheDocument();
    await user.click(screen.getByRole("menuitem", { name: "Revoke" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Revoke Master server?" });
    expect(within(confirm).getByText(/stays off until you add it back/)).toBeInTheDocument();
    await user.click(within(confirm).getByRole("button", { name: "Revoke" }));

    await waitFor(() => expect(screen.queryByText("Master server")).not.toBeInTheDocument());
    expect(calls.find((c) => c.method === "DELETE")?.url).toBe("/api/admin/agents/5");
    expect(await screen.findByText("The built-in agent is off")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add it back" }));
    expect(await screen.findByText("Master server")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "POST" && c.url === "/api/admin/agents/builtin")).toBe(true);
    expect(screen.queryByText("The built-in agent is off")).not.toBeInTheDocument();
    expect(toastSuccess).toHaveBeenCalledWith("The built-in agent is back. It enrolls within a few seconds.");
    expect(within(row("Master server")).getByText("Waiting for the built-in agent to start next to this server.")).toBeInTheDocument();
  });

  it("offers the revoked built-in agent when there are no agents", async () => {
    mockBackend({ status: 200, body: { agents: [], builtin: { available: true, removed: true } } });
    renderWithProviders(<Agents />);

    expect(await screen.findByText("The built-in agent is off")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add it back" })).toBeInTheDocument();
    expect(screen.getByText("No agents yet")).toBeInTheDocument();
  });

  it("invites to add the first agent", async () => {
    mockBackend({ status: 200, body: { agents: [] } });
    renderWithProviders(<Agents />);

    expect(await screen.findByText("No agents yet")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Add agent" })).toBeInTheDocument();
  });

  it("offers a retry when the agents can't be loaded", async () => {
    const { fetchMock } = mockBackend();
    fetchMock.mockResolvedValueOnce(new Response("Bad Gateway", { status: 502 }));
    const { user } = renderWithProviders(<Agents />);

    await user.click(await screen.findByRole("button", { name: "Try again" }));

    expect(await screen.findByText("Amsterdam")).toBeInTheDocument();
  });
});
