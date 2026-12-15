import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { AgentContainers, AgentSummary } from "@/lib/agents";
import type { Monitor } from "@/lib/monitors";
import type { Channel } from "@/lib/notifications";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { MonitorEditor } from "./monitor-editor";
import { optionNames, pickOption } from "@/test/select";

const toastError = vi.fn();
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: (...a: unknown[]) => toastError(...a) } }));

const STORED: Monitor = {
  id: 7,
  name: "API",
  type: "http",
  config: {
    url: "https://api.example.com/health",
    method: "POST",
    headers: { Authorization: "Bearer abc", "X-Probe": "1" },
    body: '{"ping":true}',
    follow_redirects: false,
    accepted_statuses: ["200-299", "301"],
    ignore_tls_errors: false,
    basic_auth: { username: "ada", password: "…a1b2" },
    json: { path: "status", op: "equals", value: "ok" },
  },
  interval_seconds: 120,
  timeout_seconds: 15,
  retries: 2,
  paused: false,
  tags: ["prod"],
  channel_ids: [],
  locations: ["master"],
  confirmation: "quorum",
  public_url: null,
  status: "up",
  status_since: "2026-12-10T10:00:00Z",
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
};

type Call = { method: string; url: string; body: unknown };

// A stored server monitor that goes down once a value has been past its
// threshold for 10 minutes, with load off.
const SERVER_CONFIG = {
  cpu_percent: 85,
  memory_percent: 90,
  swap_percent: 80,
  disk_percent: 95,
  load: 0,
  disks: [{ mount: "/data", percent: 97 }],
  alerts: {
    cpu: { action: "down", for_minutes: 10 },
    memory: { action: "down", for_minutes: 10 },
    swap: { action: "notify", for_minutes: 10 },
    disk: { action: "down", for_minutes: 0 },
    load: { action: "off", for_minutes: 10 },
  },
  notify_reboot: false,
};

function channel(id: number, name: string, extra: Partial<Channel> = {}): Channel {
  return {
    id,
    name,
    type: "webhook",
    config: { url: "https://hooks.example.com" },
    is_default: false,
    enabled: true,
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
    ...extra,
  };
}

// The backend answers a write with `answer`, or echoes the body back as the
// saved monitor. The channel list is `channels`, or a 500 with null; the
// agent list likewise `agents`. Every agent reports `containers`.
function mockBackend(
  answer?: { status: number; body: unknown },
  channels: Channel[] | null = [],
  agents: AgentSummary[] | null = [],
  containers: AgentContainers = { names: null, error: "" },
) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/notifications/channels") return channels ? json(200, { channels }) : json(500, { error: "boom" });
      if (url === "/api/agents") return agents ? json(200, { agents }) : json(500, { error: "boom" });
      if (/^\/api\/agents\/\d+\/containers$/.test(url)) return json(200, containers);
      if (answer) return json(answer.status, answer.body);
      return json(method === "POST" ? 201 : 200, { monitor: { ...STORED, ...(body as object), id: 7 } });
    }),
  );
  return calls;
}

function renderEditor(monitor: Monitor | null) {
  const onSaved = vi.fn();
  const onChanged = vi.fn();
  const view = renderWithProviders(
    <MonitorEditor open onOpenChange={vi.fn()} monitor={monitor} knownTags={["prod", "eu"]} onSaved={onSaved} onChanged={onChanged} />,
  );
  return { ...view, onSaved, onChanged, sheet: screen.getByRole("dialog") };
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastError.mockClear();
});

describe("MonitorEditor", () => {
  it("adds an HTTP monitor with the settings that were set", async () => {
    const calls = mockBackend();
    const { user, sheet, onSaved } = renderEditor(null);

    expect(within(sheet).getByRole("radio", { name: /HTTP\(S\) request/ })).toBeChecked();
    await user.type(within(sheet).getByLabelText("Name"), "Website");
    await user.type(within(sheet).getByLabelText("Tags"), "prod,eu{Enter}");
    await user.type(within(sheet).getByLabelText("URL to check"), "https://example.com");
    await user.click(within(sheet).getByRole("button", { name: "More settings" }));
    await user.type(within(sheet).getByLabelText("Headers"), "X-Probe: statusly");
    await user.type(within(sheet).getByLabelText("Keyword"), "Welcome");
    await user.clear(within(sheet).getByLabelText("Interval (seconds)"));
    await user.type(within(sheet).getByLabelText("Interval (seconds)"), "30");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({ id: 7 }), true));
    const post = writes(calls)[0];
    expect(post.url).toBe("/api/monitors");
    expect(post.body).toEqual({
      name: "Website",
      type: "http",
      config: {
        url: "https://example.com",
        method: "GET",
        headers: { "X-Probe": "statusly" },
        accepted_statuses: ["200-299"],
        follow_redirects: true,
        ignore_tls_errors: false,
        keyword: { value: "Welcome", absent: false },
      },
      interval_seconds: 30,
      timeout_seconds: 10,
      retries: 0,
      tags: ["prod", "eu"],
      channel_ids: [],
      locations: ["master"],
      confirmation: "quorum",
      public_url: "",
    });
  });

  it("checks the form before sending it", async () => {
    const calls = mockBackend();
    const { user, sheet } = renderEditor(null);

    await user.type(within(sheet).getByLabelText("URL to check"), "ftp://example.com");
    await user.clear(within(sheet).getByLabelText("Timeout (seconds)"));
    await user.type(within(sheet).getByLabelText("Timeout (seconds)"), "60");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    expect(await within(sheet).findByText("Enter a name.")).toBeInTheDocument();
    expect(within(sheet).getByText("Enter a URL that starts with http:// or https://.")).toBeInTheDocument();
    expect(within(sheet).getByLabelText("URL to check")).toHaveAttribute("aria-invalid", "true");
    expect(writes(calls)).toEqual([]);

    // The timeout is checked against the interval once the rest is valid.
    await user.type(within(sheet).getByLabelText("Name"), "Website");
    await user.clear(within(sheet).getByLabelText("URL to check"));
    await user.type(within(sheet).getByLabelText("URL to check"), "https://example.com");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    expect(await within(sheet).findByText("Use a timeout shorter than the interval.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);
  });

  it("adds a ping monitor", async () => {
    const calls = mockBackend();
    const { user, sheet } = renderEditor(null);

    await user.click(within(sheet).getByRole("radio", { name: /Ping \(ICMP\)/ }));
    await user.type(within(sheet).getByLabelText("Name"), "Router");
    await user.type(within(sheet).getByLabelText("Host name or IP address"), "http://192.0.2.1");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    expect(await within(sheet).findByText("Enter only the host, without http:// or a path.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(sheet).getByLabelText("Host name or IP address"));
    await user.type(within(sheet).getByLabelText("Host name or IP address"), "192.0.2.1");
    await user.clear(within(sheet).getByLabelText("Packets"));
    await user.type(within(sheet).getByLabelText("Packets"), "5");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toEqual({
      name: "Router",
      type: "ping",
      config: { host: "192.0.2.1", count: 5 },
      interval_seconds: 60,
      timeout_seconds: 10,
      retries: 0,
      tags: [],
      channel_ids: [],
      locations: ["master"],
      confirmation: "quorum",
      public_url: "",
    });
  });

  it("shows the backend's field errors on the matching fields", async () => {
    mockBackend({
      status: 422,
      body: {
        error: "Check the highlighted fields.",
        fields: {
          name: "Use at most 100 characters.",
          "config.url": "Use a host name, not localhost.",
          "config.json.path": 'Use keys separated by dots, such as "data.status".',
          config: 'unknown setting "timeout"',
        },
      },
    });
    const { user, sheet } = renderEditor(null);

    await user.type(within(sheet).getByLabelText("Name"), "Website");
    await user.type(within(sheet).getByLabelText("URL to check"), "https://localhost");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    expect(await within(sheet).findByText("Use at most 100 characters.")).toBeInTheDocument();
    expect(within(sheet).getByLabelText("Name")).toHaveAttribute("aria-invalid", "true");
    expect(within(sheet).getByLabelText("URL to check")).toHaveAttribute("aria-invalid", "true");
    // The error opens "More settings" to show the field it is about.
    expect(within(sheet).getByLabelText("Path")).toHaveAttribute("aria-invalid", "true");
    expect(within(sheet).getByText('Use keys separated by dots, such as "data.status".')).toBeInTheDocument();
    // A problem without a field of its own goes to a toast.
    expect(toastError).toHaveBeenCalledWith('unknown setting "timeout"');
  });

  it("adds a DNS monitor and checks the expected value against the record type", async () => {
    const calls = mockBackend();
    const { user, sheet, onSaved } = renderEditor(null);

    await user.click(within(sheet).getByRole("radio", { name: /DNS record/ }));
    await user.type(within(sheet).getByLabelText("Name"), "Mail");
    await user.type(within(sheet).getByLabelText("Domain name"), "example.com");
    // An A record's expected value is an IPv4 address.
    await user.type(within(sheet).getByLabelText("Expected value"), "mx1.example.com");
    await user.type(within(sheet).getByLabelText("DNS server"), "1.1.1.1:5353");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    expect(await within(sheet).findByText("Enter an IPv4 address, such as 192.0.2.1.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    // For MX it is the mail server's host name.
    await pickOption(user, within(sheet).getByLabelText("Record type"), "MX (mail server)");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({ id: 7 }), true));
    expect(writes(calls)[0].body).toMatchObject({
      name: "Mail",
      type: "dns",
      config: { hostname: "example.com", record_type: "MX", resolver: "1.1.1.1:5353", expected: "mx1.example.com" },
    });
  });

  it("edits a monitor and keeps its saved password", async () => {
    const calls = mockBackend();
    const { user, sheet, onSaved } = renderEditor(STORED);

    expect(within(sheet).queryByRole("radiogroup")).not.toBeInTheDocument();
    expect(within(sheet).getByLabelText("Name")).toHaveValue("API");
    expect(within(sheet).getByLabelText("Method")).toHaveTextContent("POST");
    // Settings beyond the URL are set, so "More settings" starts open.
    expect(within(sheet).getByLabelText("Headers")).toHaveValue("Authorization: Bearer abc\nX-Probe: 1");
    expect(within(sheet).getByLabelText("Accepted status codes")).toHaveValue("200-299, 301");
    expect(within(sheet).getByLabelText("Password (basic auth)")).toHaveValue("");
    expect(within(sheet).getByText("A password is saved. Leave this empty to keep it.")).toBeInTheDocument();

    await user.clear(within(sheet).getByLabelText("Name"));
    await user.type(within(sheet).getByLabelText("Name"), "Public API");
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({ name: "Public API" }), false));
    const patch = writes(calls)[0];
    expect(patch.method).toBe("PATCH");
    expect(patch.url).toBe("/api/monitors/7");
    expect(patch.body).toEqual({
      name: "Public API",
      type: "http",
      config: {
        url: "https://api.example.com/health",
        method: "POST",
        headers: { Authorization: "Bearer abc", "X-Probe": "1" },
        body: '{"ping":true}',
        accepted_statuses: ["200-299", "301"],
        follow_redirects: false,
        ignore_tls_errors: false,
        basic_auth: { username: "ada" },
        json: { path: "status", op: "equals", value: "ok" },
      },
      interval_seconds: 120,
      timeout_seconds: 15,
      retries: 2,
      tags: ["prod"],
      channel_ids: [],
      locations: ["master"],
      confirmation: "quorum",
      public_url: "",
    });
  });

  it("adds a TCP monitor with its host and port", async () => {
    const calls = mockBackend();
    const { user, sheet, onSaved } = renderEditor(null);

    await user.click(within(sheet).getByRole("radio", { name: /TCP port/ }));
    expect(within(sheet).queryByLabelText("URL to check")).not.toBeInTheDocument();
    await user.type(within(sheet).getByLabelText("Name"), "Database");
    await user.type(within(sheet).getByLabelText("Host name or IP address"), "db.example.com:5432");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    expect(await within(sheet).findByText("Put the port in the port field, not in the host.")).toBeInTheDocument();
    expect(within(sheet).getByLabelText("Port")).toHaveAttribute("aria-invalid", "true");
    expect(writes(calls)).toEqual([]);

    await user.clear(within(sheet).getByLabelText("Host name or IP address"));
    await user.type(within(sheet).getByLabelText("Host name or IP address"), "db.example.com");
    await user.type(within(sheet).getByLabelText("Port"), "5432");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({ id: 7 }), true));
    expect(writes(calls)[0].body).toEqual({
      name: "Database",
      type: "tcp",
      config: { host: "db.example.com", port: 5432 },
      interval_seconds: 60,
      timeout_seconds: 10,
      retries: 0,
      tags: [],
      channel_ids: [],
      locations: ["master"],
      confirmation: "quorum",
      public_url: "",
    });
  });

  it("gives a monitor without a web address its own URL for status pages", async () => {
    const calls = mockBackend();
    const { user, sheet, onSaved } = renderEditor(null);

    await user.click(within(sheet).getByRole("radio", { name: /TCP port/ }));
    await user.type(within(sheet).getByLabelText("Name"), "Game server");
    await user.type(within(sheet).getByLabelText("Host name or IP address"), "play.example.com");
    await user.type(within(sheet).getByLabelText("Port"), "25565");
    const publicUrl = within(sheet).getByLabelText("Public URL (optional)");
    await user.type(publicUrl, "https://admin:hunter2@example.com/play");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    expect(
      await within(sheet).findByText("Leave the user and password out: everyone who opens a status page sees this URL."),
    ).toBeInTheDocument();
    expect(publicUrl).toHaveAttribute("aria-invalid", "true");
    expect(writes(calls)).toEqual([]);

    await user.clear(publicUrl);
    await user.type(publicUrl, " https://example.com/play ");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toMatchObject({ type: "tcp", public_url: "https://example.com/play" });
  });

  it("removes a monitor's own URL when it is cleared", async () => {
    const calls = mockBackend();
    const { user, sheet } = renderEditor({ ...STORED, public_url: "https://example.com" });

    const publicUrl = within(sheet).getByLabelText("Public URL (optional)");
    expect(publicUrl).toHaveValue("https://example.com");
    await user.clear(publicUrl);
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toMatchObject({ public_url: "" });
  });

  it("adds a push monitor without a timeout", async () => {
    const calls = mockBackend();
    const { user, sheet, onSaved } = renderEditor(null);

    await user.click(within(sheet).getByRole("radio", { name: /Push \(heartbeat\)/ }));
    expect(within(sheet).queryByLabelText("Timeout (seconds)")).not.toBeInTheDocument();
    expect(within(sheet).getByText("The push URL appears here once you add the monitor.")).toBeInTheDocument();
    await user.type(within(sheet).getByLabelText("Name"), "Nightly backup");
    await user.clear(within(sheet).getByLabelText("Grace (seconds)"));
    await user.type(within(sheet).getByLabelText("Grace (seconds)"), "90000");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    expect(await within(sheet).findByText("Use 0 to 86400 seconds.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(sheet).getByLabelText("Grace (seconds)"));
    await user.type(within(sheet).getByLabelText("Grace (seconds)"), "300");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalledWith(expect.objectContaining({ id: 7 }), true));
    expect(writes(calls)[0].body).toEqual({
      name: "Nightly backup",
      type: "push",
      config: { grace_seconds: 300 },
      interval_seconds: 60,
      timeout_seconds: 10,
      retries: 0,
      tags: [],
      channel_ids: [],
      locations: ["master"],
      confirmation: "quorum",
      public_url: "",
    });
  });

  it("shows a push monitor's URL and makes a new one", async () => {
    const pushed: Monitor = {
      ...STORED,
      type: "push",
      config: { grace_seconds: 60 },
      interval_seconds: 60,
      timeout_seconds: 50,
      push_token: "OLDTOKEN",
      push_url: "https://status.example.com/api/push/OLDTOKEN",
    };
    const renewed = { ...pushed, push_token: "NEWTOKEN", push_url: "https://status.example.com/api/push/NEWTOKEN" };
    const calls: Call[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init: RequestInit = {}) => {
        const method = init.method ?? "GET";
        const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
        calls.push({ method, url, body });
        const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
        if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
        if (url === "/api/notifications/channels") return json(200, { channels: [] });
        if (url === "/api/monitors/7/push-token") return json(200, { monitor: renewed });
        return json(200, { monitor: { ...pushed, ...(body as object) } });
      }),
    );
    const { user, sheet, onChanged, onSaved, rerender } = renderEditor(pushed);

    expect(within(sheet).getByLabelText("URL to call")).toHaveValue(pushed.push_url);
    expect(within(sheet).getByLabelText("Report down")).toHaveValue(`curl -fsS -m 10 --retry 3 -o /dev/null "${pushed.push_url}?status=down&msg=Backup%20failed"`);
    await user.click(within(sheet).getByRole("button", { name: "Copy URL to call" }));
    expect(await navigator.clipboard.readText()).toBe(pushed.push_url);

    // A new URL needs a confirmation, then goes to the parent.
    await user.click(within(sheet).getByRole("button", { name: "New push URL" }));
    expect(writes(calls)).toEqual([]);
    await user.click(screen.getByRole("button", { name: "Make a new URL" }));
    await waitFor(() => expect(onChanged).toHaveBeenCalledWith(renewed));
    expect(writes(calls).map((c) => `${c.method} ${c.url}`)).toEqual(["POST /api/monitors/7/push-token"]);
    rerender(
      <MonitorEditor open onOpenChange={vi.fn()} monitor={renewed} knownTags={[]} onSaved={onSaved} onChanged={onChanged} />,
    );
    expect(screen.getByLabelText("URL to call")).toHaveValue(renewed.push_url);

    // The hidden timeout follows a shorter interval, so the backend takes it.
    await user.clear(screen.getByLabelText("Interval (seconds)"));
    await user.type(screen.getByLabelText("Interval (seconds)"), "30");
    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls).at(-1)?.body).toEqual(expect.objectContaining({ interval_seconds: 30, timeout_seconds: 29 }));
  });

  it("picks the default channels for a new monitor and sends the picks", async () => {
    const calls = mockBackend(undefined, [channel(1, "Ops", { is_default: true }), channel(2, "Pager", { enabled: false })]);
    const { user, sheet } = renderEditor(null);

    const ops = await within(sheet).findByRole("checkbox", { name: /^Ops/ });
    const pager = within(sheet).getByRole("checkbox", { name: /^Pager/ });
    expect(ops).toBeChecked();
    expect(pager).not.toBeChecked();
    expect(within(sheet).getByText("Off")).toBeInTheDocument();

    await user.click(ops);
    await user.click(pager);
    await user.type(within(sheet).getByLabelText("Name"), "Website");
    await user.type(within(sheet).getByLabelText("URL to check"), "https://example.com");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toMatchObject({ channel_ids: [2] });
  });

  it("shows an edited monitor's own channels, not the defaults", async () => {
    const calls = mockBackend(undefined, [channel(1, "Ops", { is_default: true }), channel(2, "Pager")]);
    const { user, sheet } = renderEditor({ ...STORED, channel_ids: [2] });

    expect(await within(sheet).findByRole("checkbox", { name: /^Pager/ })).toBeChecked();
    expect(within(sheet).getByRole("checkbox", { name: /^Ops/ })).not.toBeChecked();
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toMatchObject({ channel_ids: [2] });
  });

  it("leaves the channels to the backend when the list doesn't load", async () => {
    const calls = mockBackend(undefined, null);
    const { user, sheet } = renderEditor(null);

    expect(await within(sheet).findByText(/The channels couldn't be loaded/)).toBeInTheDocument();
    await user.type(within(sheet).getByLabelText("Name"), "Website");
    await user.type(within(sheet).getByLabelText("URL to check"), "https://example.com");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).not.toHaveProperty("channel_ids");
  });

  it("runs a new monitor from the locations picked, with the rule for when it is down", async () => {
    const calls = mockBackend(undefined, [], [
      { id: 4, name: "Amsterdam", status: "online", last_seen_at: "2026-12-10T10:00:00Z" },
      { id: 5, name: "Frankfurt", status: "offline", last_seen_at: "2026-12-09T10:00:00Z" },
      { id: 6, name: "Paris", status: "pending", last_seen_at: null },
    ]);
    const { user, sheet, onSaved } = renderEditor(null);

    const runFrom = within(sheet).getByRole("group", { name: "Run from" });
    await within(runFrom).findByRole("checkbox", { name: "Amsterdam" });
    // Only online agents are offered for a new pick.
    expect(within(runFrom).getAllByRole("checkbox").map((c) => c.getAttribute("id"))).toEqual(["location-master", "location-4"]);
    expect(within(runFrom).getByRole("checkbox", { name: "This server" })).toBeChecked();
    expect(within(sheet).queryByLabelText("Confirm down when")).not.toBeInTheDocument();

    await user.click(within(runFrom).getByRole("checkbox", { name: "Amsterdam" }));
    const rule = within(sheet).getByLabelText("Confirm down when");
    expect(rule).toHaveTextContent("Most locations fail");
    expect(within(sheet).getByText("More than half of the locations must fail. Offline agents don't count.")).toBeInTheDocument();
    await pickOption(user, rule, "All locations fail");
    expect(within(sheet).getByText("Every location must fail. Offline agents don't count.")).toBeInTheDocument();

    await user.type(within(sheet).getByLabelText("Name"), "Website");
    await user.type(within(sheet).getByLabelText("URL to check"), "https://example.com");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toMatchObject({ locations: ["master", "4"], confirmation: "all" });
  });

  it("hides the rule with one location left, and refuses none", async () => {
    const calls = mockBackend(undefined, [], [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }]);
    const { user, sheet } = renderEditor({ ...STORED, locations: ["master", "4"], confirmation: "any" });

    const runFrom = within(sheet).getByRole("group", { name: "Run from" });
    expect(within(sheet).getByLabelText("Confirm down when")).toHaveTextContent("One location fails");
    await user.click(within(runFrom).getByRole("checkbox", { name: "This server" }));
    expect(within(sheet).queryByLabelText("Confirm down when")).not.toBeInTheDocument();
    await user.click(await within(runFrom).findByRole("checkbox", { name: "Amsterdam" }));
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    expect(await within(sheet).findByText("Pick at least one location to run from.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);
  });

  it("keeps a stored agent that isn't online, and says so", async () => {
    const calls = mockBackend(undefined, [], [
      { id: 4, name: "Amsterdam", status: "online", last_seen_at: "2026-12-10T10:00:00Z" },
      { id: 5, name: "Frankfurt", status: "offline", last_seen_at: "2026-12-09T10:00:00Z" },
    ]);
    const { user, sheet, onSaved } = renderEditor({ ...STORED, locations: ["5"] });

    const runFrom = within(sheet).getByRole("group", { name: "Run from" });
    expect(await within(runFrom).findByRole("checkbox", { name: "Frankfurt (offline)" })).toBeChecked();
    expect(within(sheet).getByText("An offline agent doesn't check or count until it is back.")).toBeInTheDocument();
    await user.click(within(runFrom).getByRole("checkbox", { name: "Amsterdam" }));
    await user.click(within(runFrom).getByRole("checkbox", { name: "This server" }));
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    // In the backend's order, whatever order they were picked in.
    expect(writes(calls)[0].body).toMatchObject({ locations: ["master", "4", "5"], confirmation: "quorum" });
  });

  it("runs a push monitor on this server, whatever was picked", async () => {
    const calls = mockBackend(undefined, [], [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }]);
    const { user, sheet, onSaved } = renderEditor(null);

    await user.click(await within(sheet).findByRole("checkbox", { name: "Amsterdam" }));
    await user.click(within(sheet).getByRole("radio", { name: /Push \(heartbeat\)/ }));
    expect(within(sheet).queryByRole("group", { name: "Run from" })).not.toBeInTheDocument();
    expect(within(sheet).queryByLabelText("Confirm down when")).not.toBeInTheDocument();
    expect(within(sheet).getByText("Push monitors run on this server.")).toBeInTheDocument();

    await user.type(within(sheet).getByLabelText("Name"), "Nightly backup");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toMatchObject({ locations: ["master"] });
  });

  it("runs a server monitor on an agent, never this server, and sends its thresholds", async () => {
    const calls = mockBackend(undefined, [], [
      { id: 5, name: "Frankfurt", status: "offline", last_seen_at: "2026-12-09T10:00:00Z" },
      { id: 4, name: "Amsterdam", status: "online", last_seen_at: "2026-12-10T10:00:00Z" },
    ]);
    const { user, sheet, onSaved } = renderEditor(null);

    await within(sheet).findByRole("checkbox", { name: "Amsterdam" });
    await user.click(within(sheet).getByRole("radio", { name: /Server health/ }));
    const runFrom = within(sheet).getByLabelText("Run from");
    // The online agent, though it isn't the first.
    await waitFor(() => expect(runFrom).toHaveTextContent("Amsterdam"));
    expect(await optionNames(user, runFrom)).toEqual(["Frankfurt (offline)", "Amsterdam"]);
    expect(within(sheet).getByLabelText("CPU usage (%)")).toHaveValue(90);
    // Load has no threshold yet, so its alert starts off, greyed out.
    expect(within(sheet).getByLabelText("Load average")).toHaveValue(0);
    expect(within(sheet).getByLabelText("Load average")).toBeDisabled();
    expect(within(within(sheet).getByRole("group", { name: "Load" })).getByLabelText("Alert")).toHaveTextContent("Off");
    expect(within(within(sheet).getByRole("group", { name: "CPU" })).getByLabelText("Alert")).toHaveTextContent("Notify");
    expect(within(sheet).getByRole("switch", { name: "Notify when the server restarts" })).toBeChecked();

    await user.type(within(sheet).getByLabelText("Name"), "Web server");
    await user.clear(within(sheet).getByLabelText("CPU usage (%)"));
    await user.type(within(sheet).getByLabelText("CPU usage (%)"), "80");
    await user.click(within(sheet).getByRole("button", { name: "Add mount" }));
    await user.type(within(sheet).getByLabelText("Mount"), "data");
    await user.clear(within(sheet).getByLabelText("Threshold (%)"));
    await user.type(within(sheet).getByLabelText("Threshold (%)"), "95");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    expect(await within(sheet).findByText("Enter a path that starts with /, such as /data.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    // A second row for the same mount is refused, and can be removed.
    await user.click(within(sheet).getByRole("button", { name: "Add mount" }));
    const [first, second] = within(sheet).getAllByLabelText("Mount");
    await user.clear(first);
    await user.type(first, "/data");
    await user.type(second, "/data");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    expect(await within(sheet).findByText("Enter each mount once.")).toBeInTheDocument();
    await user.click(within(sheet).getByRole("button", { name: "Remove mount 2" }));
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toEqual({
      name: "Web server",
      type: "server",
      config: {
        cpu_percent: 80,
        memory_percent: 90,
        swap_percent: 0,
        disk_percent: 90,
        load: 0,
        disks: [{ mount: "/data", percent: 95 }],
        alerts: {
          cpu: { action: "notify", for_minutes: 5 },
          memory: { action: "notify", for_minutes: 5 },
          swap: { action: "off", for_minutes: 5 },
          disk: { action: "notify", for_minutes: 0 },
          load: { action: "off", for_minutes: 5 },
        },
        notify_reboot: true,
      },
      interval_seconds: 60,
      timeout_seconds: 10,
      retries: 0,
      tags: [],
      channel_ids: [],
      locations: ["4"],
      confirmation: "quorum",
      public_url: "",
    });
  });

  it("runs a server monitor on an agent, and shows the backend's errors on its mounts", async () => {
    const calls = mockBackend(
      {
        status: 422,
        body: {
          error: "Check the highlighted fields.",
          fields: { locations: "This agent already has a monitor of this type.", "config.disks.0.mount": "Use each mount once." },
        },
      },
      [],
      [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }],
    );
    const { user, sheet } = renderEditor(null);

    await within(sheet).findByRole("checkbox", { name: "Amsterdam" });
    await user.click(within(sheet).getByRole("radio", { name: /Server health/ }));
    const runFrom = within(sheet).getByLabelText("Run from");
    expect(runFrom).toHaveTextContent("Amsterdam");
    expect(await optionNames(user, runFrom)).toEqual(["Amsterdam"]);
    await user.type(within(sheet).getByLabelText("Name"), "Web server");
    await user.click(within(sheet).getByRole("button", { name: "Add mount" }));
    await user.type(within(sheet).getByLabelText("Mount"), "/data");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    expect(await within(sheet).findByText("This agent already has a monitor of this type.")).toBeInTheDocument();
    expect(within(sheet).getByText("Use each mount once.")).toBeInTheDocument();
    expect(within(sheet).getByLabelText("Mount")).toHaveAttribute("aria-invalid", "true");
    expect(toastError).not.toHaveBeenCalled();
    expect(writes(calls)[0].body).toMatchObject({ type: "server", locations: ["4"] });
  });

  it("edits a stored server monitor with settings missing from its config", async () => {
    const calls = mockBackend(undefined, [], [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }]);
    const { user, sheet, onSaved } = renderEditor({ ...STORED, type: "server", config: { cpu_percent: 0, disks: [{ mount: "/" }] }, locations: ["4"] });

    expect(within(sheet).getByLabelText("CPU usage (%)")).toHaveValue(0);
    expect(within(sheet).getByLabelText("Memory usage (%)")).toHaveValue(90);
    expect(within(sheet).getByLabelText("Mount")).toHaveValue("/");
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toMatchObject({
      config: {
        cpu_percent: 0,
        memory_percent: 90,
        disk_percent: 90,
        load: 0,
        disks: [{ mount: "/", percent: 90 }],
        // A threshold of 0 is off.
        alerts: { cpu: { action: "off", for_minutes: 5 }, memory: { action: "notify", for_minutes: 5 } },
      },
      locations: ["4"],
    });
  });

  it("saves a stored server monitor's alerts back as they were", async () => {
    const calls = mockBackend(undefined, [], [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }]);
    const { user, sheet, onSaved } = renderEditor({ ...STORED, type: "server", config: SERVER_CONFIG, locations: ["4"] });

    const cpu = within(sheet).getByRole("group", { name: "CPU" });
    expect(within(cpu).getByLabelText("Alert")).toHaveTextContent("Mark down");
    expect(within(cpu).getByLabelText("For (minutes)")).toHaveValue(10);
    expect(within(sheet).getByRole("switch", { name: "Notify when the server restarts" })).not.toBeChecked();
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect((writes(calls)[0].body as { config: unknown }).config).toEqual(SERVER_CONFIG);
  });

  it("turns a server alert off keeping its threshold, and asks for one to turn load on", async () => {
    const calls = mockBackend(undefined, [], [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }]);
    const { user, sheet, onSaved } = renderEditor({ ...STORED, type: "server", config: SERVER_CONFIG, locations: ["4"] });

    const cpu = within(sheet).getByRole("group", { name: "CPU" });
    await pickOption(user, within(cpu).getByLabelText("Alert"), "Off");
    expect(within(cpu).getByLabelText("CPU usage (%)")).toBeDisabled();
    expect(within(cpu).getByLabelText("For (minutes)")).toBeDisabled();

    // Load is off with a threshold of 0, and has no default to start from.
    const load = within(sheet).getByRole("group", { name: "Load" });
    expect(within(load).getByLabelText("Load average")).toBeDisabled();
    await pickOption(user, within(load).getByLabelText("Alert"), "Notify");
    expect(within(load).getByLabelText("Load average")).toBeEnabled();
    await user.click(within(sheet).getByRole("button", { name: "Save" }));
    expect(await within(load).findByText("Enter a threshold above 0, or turn this alert off.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(load).getByLabelText("Load average"));
    await user.type(within(load).getByLabelText("Load average"), "4");
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect((writes(calls)[0].body as { config: unknown }).config).toEqual({
      ...SERVER_CONFIG,
      load: 4,
      alerts: { ...SERVER_CONFIG.alerts, cpu: { action: "off", for_minutes: 10 }, load: { action: "notify", for_minutes: 10 } },
    });
  });

  it("fills in the usual threshold when a percentage alert is turned on", async () => {
    mockBackend(undefined, [], [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }]);
    const { user, sheet } = renderEditor({ ...STORED, type: "server", config: SERVER_CONFIG, locations: ["4"] });

    const swap = within(sheet).getByRole("group", { name: "Swap" });
    await pickOption(user, within(swap).getByLabelText("Alert"), "Off");
    // An emptied threshold turned off goes back to 0, off.
    const memory = within(sheet).getByRole("group", { name: "Memory" });
    await user.clear(within(memory).getByLabelText("Memory usage (%)"));
    await pickOption(user, within(memory).getByLabelText("Alert"), "Off");
    expect(within(memory).getByLabelText("Memory usage (%)")).toHaveValue(0);
    await pickOption(user, within(memory).getByLabelText("Alert"), "Notify");
    expect(within(memory).getByLabelText("Memory usage (%)")).toHaveValue(90);
    // Back on, swap keeps the threshold it had.
    await pickOption(user, within(swap).getByLabelText("Alert"), "Notify");
    expect(within(swap).getByLabelText("Swap usage (%)")).toHaveValue(80);
  });

  it("keeps the stored agent when the agent list doesn't load, and shows a refused location", async () => {
    const calls = mockBackend(
      { status: 422, body: { error: "Check the highlighted fields.", fields: { locations: "Pick an agent that exists." } } },
      [],
      null,
    );
    const { user, sheet } = renderEditor({ ...STORED, locations: ["9"] });

    const runFrom = within(sheet).getByRole("group", { name: "Run from" });
    expect(within(runFrom).getAllByRole("checkbox").map((c) => c.getAttribute("id"))).toEqual(["location-master", "location-9"]);
    expect(within(runFrom).getByRole("checkbox", { name: "Agent #9" })).toBeChecked();
    await user.click(within(sheet).getByRole("button", { name: "Save" }));

    expect(await within(sheet).findByText("Pick an agent that exists.")).toBeInTheDocument();
    expect(within(runFrom).getByRole("checkbox", { name: "Agent #9" })).toHaveAttribute("aria-invalid", "true");
    expect(writes(calls)[0].body).toMatchObject({ locations: ["9"] });
  });

  it("offers the agent-only types only once there is an agent to run them from", async () => {
    mockBackend();
    const { sheet } = renderEditor(null);

    const docker = within(sheet).getByRole("radio", { name: /Docker container/ });
    const server = within(sheet).getByRole("radio", { name: /Server health/ });
    await waitFor(() => expect(within(sheet).getAllByText(/Runs from an agent; an admin adds one under Agents\./)).toHaveLength(2));
    expect(docker).toBeDisabled();
    expect(server).toBeDisabled();
  });

  it("adds a Docker monitor on an agent, offering the agent's containers", async () => {
    const calls = mockBackend(
      undefined,
      [],
      [
        { id: 4, name: "Amsterdam", status: "offline", last_seen_at: null },
        { id: 5, name: "Berlin", status: "online", last_seen_at: "2026-12-10T10:00:00Z" },
      ],
      { names: ["db", "web"], error: "" },
    );
    const { user, sheet, onSaved } = renderEditor(null);

    await within(sheet).findByRole("checkbox", { name: "Berlin" });
    await user.click(within(sheet).getByRole("radio", { name: /Docker container/ }));
    const runFrom = within(sheet).getByLabelText("Run from");
    expect(runFrom).toHaveTextContent("Berlin");
    expect(await optionNames(user, runFrom)).toEqual(["Amsterdam (offline)", "Berlin"]);
    expect(await within(sheet).findByText(/The agent reported 2 containers/)).toBeInTheDocument();
    const container = within(sheet).getByLabelText("Container name or ID");
    expect(await optionNames(user, container)).toEqual(["db", "web"]);

    await user.type(within(sheet).getByLabelText("Name"), "Web");
    await user.type(container, "web/1");
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));
    expect(await within(sheet).findByText("Enter a container name or ID, such as web or 3f2a9c1b7d4e.")).toBeInTheDocument();
    await user.clear(container);
    await user.type(container, "web");
    await user.click(within(sheet).getByLabelText("Healthy required"));
    await user.click(within(sheet).getByRole("button", { name: "Add monitor" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(writes(calls)[0].body).toMatchObject({
      type: "docker",
      config: { container: "web", require_healthy: true },
      locations: ["5"],
    });
    expect(calls.map((c) => c.url)).toContain("/api/agents/5/containers");
  });

  it("shows a Docker monitor left on this server, and why the agent can't list containers", async () => {
    mockBackend(undefined, [], [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }], {
      names: [],
      error: "can't reach Docker at /var/run/docker.sock: permission denied",
    });
    const { user, sheet } = renderEditor({ ...STORED, type: "docker", config: { container: "web", require_healthy: false } });

    const runFrom = within(sheet).getByLabelText("Run from");
    expect(runFrom).toHaveTextContent("This server");
    expect(within(sheet).getByText("This type checks the server it runs on, so it runs from an agent.")).toBeInTheDocument();

    await pickOption(user, runFrom, "Amsterdam");
    expect(await optionNames(user, runFrom)).toEqual(["Amsterdam"]);
    expect(
      await within(sheet).findByText(/The agent can't list them: can't reach Docker at \/var\/run\/docker\.sock: permission denied/),
    ).toBeInTheDocument();
  });
});

describe("MonitorEditor test button", () => {
  const down = { status: 200, body: { result: { status: "down", latency_ms: 42, message: "connection refused" } } };

  it("tests a new monitor's settings once without saving it, and drops the result when they change", async () => {
    const calls = mockBackend(down);
    const { user, sheet, onSaved } = renderEditor(null);

    // No name yet: a test needs only what the check uses.
    await user.type(within(sheet).getByLabelText("URL to check"), "https://example.com");
    await user.click(within(sheet).getByRole("button", { name: "Test" }));

    const panel = await within(sheet).findByRole("status");
    await waitFor(() => expect(panel).toHaveTextContent("Down"));
    expect(panel).toHaveTextContent("42 ms");
    expect(panel).toHaveTextContent("connection refused");
    expect(panel).toHaveTextContent("One check from this server. Nothing is saved, so it doesn't count toward uptime.");
    // Without an online agent there is nowhere else to test from.
    expect(within(sheet).queryByRole("combobox", { name: "Test from" })).not.toBeInTheDocument();
    expect(writes(calls)).toHaveLength(1);
    expect(writes(calls)[0]).toMatchObject({
      method: "POST",
      url: "/api/monitors/test?location=master",
      body: { name: "", type: "http", config: { url: "https://example.com" }, timeout_seconds: 10 },
    });
    expect(onSaved).not.toHaveBeenCalled();

    await user.type(within(sheet).getByLabelText("URL to check"), "/health");
    expect(within(sheet).queryByRole("status")).not.toBeInTheDocument();
  });

  it("tests an edit against the stored monitor, keeping the stored password", async () => {
    const calls = mockBackend({ status: 200, body: { result: { status: "up", latency_ms: 8, message: "" } } });
    const { user, sheet } = renderEditor({ ...STORED, locations: ["4"] });

    await user.click(within(sheet).getByRole("button", { name: "Test" }));

    const panel = await within(sheet).findByRole("status");
    await waitFor(() => expect(panel).toHaveTextContent("Up"));
    expect(panel).toHaveTextContent("This monitor runs from agents, where the result can differ.");
    const post = writes(calls)[0];
    expect(post.url).toBe("/api/monitors/7/test?location=master");
    expect(post.body).toHaveProperty("config.basic_auth", { username: "ada" });
  });

  it("tests from an online agent picked for it, and says where it ran", async () => {
    const calls = mockBackend(down, [], [
      { id: 4, name: "Amsterdam", status: "online", last_seen_at: "2026-12-10T10:00:00Z" },
      { id: 5, name: "Frankfurt", status: "offline", last_seen_at: "2026-12-09T10:00:00Z" },
    ]);
    const { user, sheet } = renderEditor({ ...STORED, locations: ["4"] });

    const from = await within(sheet).findByRole("combobox", { name: "Test from" });
    expect(from).toHaveTextContent("This server");
    // Only online agents can take a test.
    expect(await optionNames(user, from)).toEqual(["This server", "Amsterdam"]);
    await pickOption(user, from, "Amsterdam");
    await user.click(within(sheet).getByRole("button", { name: "Test" }));

    const panel = await within(sheet).findByRole("status");
    await waitFor(() => expect(panel).toHaveTextContent("Down"));
    expect(panel).toHaveTextContent("One check from Amsterdam. Nothing is saved, so it doesn't count toward uptime.");
    expect(panel).not.toHaveTextContent("This monitor runs from agents");
    expect(writes(calls)[0].url).toBe("/api/monitors/7/test?location=4");
  });

  it("says why an agent couldn't run the test", async () => {
    mockBackend(
      {
        status: 422,
        body: { error: "Check the highlighted fields.", fields: { location: "The agent took the test but didn't answer in time." } },
      },
      [],
      [{ id: 4, name: "Amsterdam", status: "online", last_seen_at: null }],
    );
    const { user, sheet } = renderEditor({ ...STORED });

    await pickOption(user, await within(sheet).findByRole("combobox", { name: "Test from" }), "Amsterdam");
    await user.click(within(sheet).getByRole("button", { name: "Test" }));

    await waitFor(() => expect(toastError).toHaveBeenCalledWith("The agent took the test but didn't answer in time."));
    expect(within(sheet).queryByRole("status")).not.toBeInTheDocument();
  });

  it("checks the check's settings first, and shows the backend's problems under their fields", async () => {
    const calls = mockBackend({
      status: 422,
      body: { error: "Check the highlighted fields.", fields: { timeout_seconds: "Use a timeout shorter than the interval." } },
    });
    const { user, sheet } = renderEditor(null);

    await user.click(within(sheet).getByRole("button", { name: "Test" }));
    expect(await within(sheet).findByText("Enter a URL.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.type(within(sheet).getByLabelText("URL to check"), "https://example.com");
    await user.click(within(sheet).getByRole("button", { name: "Test" }));
    expect(await within(sheet).findByText("Use a timeout shorter than the interval.")).toBeInTheDocument();
    expect(within(sheet).queryByRole("status")).not.toBeInTheDocument();
    expect(toastError).not.toHaveBeenCalled();
  });

  it("has no test for a push monitor", async () => {
    mockBackend();
    const { user, sheet } = renderEditor(null);

    await user.click(within(sheet).getByRole("radio", { name: /Push/ }));
    expect(within(sheet).queryByRole("button", { name: "Test" })).not.toBeInTheDocument();
  });
});
