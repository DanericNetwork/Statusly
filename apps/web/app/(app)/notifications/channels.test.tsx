import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { Channel } from "@/lib/notifications";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { Channels } from "./channels";
import { pickOption } from "@/test/select";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const OPS: Channel = {
  id: 1,
  name: "Ops",
  type: "webhook",
  config: { url: "https://hooks.example.com/ops", headers: { "X-Team": "ops" }, secret: "whs…cdef" },
  is_default: true,
  enabled: true,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
};

const RECIPIENTS = [
  { id: 1, email: "admin@example.com", role: "admin", devices: 2 },
  { id: 2, email: "ann@example.com", role: "member", devices: 0 },
  { id: 3, email: "bob@example.com", role: "member", devices: 1 },
];

type Call = { method: string; url: string; body: unknown };

// The backend with `channels` stored and the channel types `types`. A write
// answers with the channel it makes; a test answers `test`.
function mockBackend(channels: Channel[], test: unknown = { ok: true }, types = { webhook: true, email: true }) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url.endsWith("/test")) return json(200, test);
      if (url === "/api/notifications/types") {
        return json(200, { types: Object.entries(types).map(([type, available]) => ({ type, available })) });
      }
      if (url === "/api/push/recipients") return json(200, { users: RECIPIENTS });
      if (method === "GET") return json(200, { channels });
      if (method === "DELETE") return new Response(null, { status: 204 });
      const stored = method === "PATCH" ? channels.find((c) => url.endsWith(`/${c.id}`)) : undefined;
      const saved = { ...OPS, id: stored?.id ?? 9, ...stored, ...(body as object) };
      return json(method === "POST" ? 201 : 200, { channel: saved });
    }),
  );
  return calls;
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("Channels", () => {
  it("lists the channels and turns one off at once", async () => {
    const calls = mockBackend([OPS, { ...OPS, id: 2, name: "Pager", is_default: false, enabled: false }]);
    const { user } = renderWithProviders(<Channels />);

    const ops = (await screen.findByText("Ops")).closest("tr")!;
    expect(ops).toHaveTextContent("Default");
    expect(ops).toHaveTextContent("hooks.example.com");
    expect(ops).toHaveTextContent("Generic webhook");
    expect(within(ops).getByRole("switch", { name: "Ops gets alerts" })).toBeChecked();
    const pager = screen.getByText("Pager").closest("tr")!;
    expect(pager).not.toHaveTextContent("Default");
    expect(within(pager).getByRole("switch", { name: "Pager gets alerts" })).not.toBeChecked();

    await user.click(within(ops).getByRole("switch", { name: "Ops gets alerts" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toEqual({ method: "PATCH", url: "/api/notifications/channels/1", body: { enabled: false } });
    await waitFor(() => expect(within(ops).getByRole("switch", { name: "Ops gets alerts" })).not.toBeChecked());
  });

  it("adds a webhook channel, and shows the backend's error when its test fails", async () => {
    const calls = mockBackend([], { ok: false, error: "status 404: no such hook" });
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByRole("radio", { name: /Generic webhook/ })).toBeChecked();

    // The test checks the settings first.
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));
    expect(await within(dialog).findByText("Enter a URL.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.type(within(dialog).getByLabelText("Name"), "Ops");
    await user.type(within(dialog).getByLabelText("URL"), "https://hooks.example.com/ops");
    await user.type(within(dialog).getByLabelText("Headers"), "X-Team: ops");
    await user.type(within(dialog).getByLabelText("Signing secret"), "whsec_0123456789abcdef");
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));

    await waitFor(() => expect(toastError).toHaveBeenCalled());
    expect(toastError).toHaveBeenCalledWith("The test message wasn't delivered.", { description: "status 404: no such hook" });
    expect(writes(calls)[0]).toEqual({
      method: "POST",
      url: "/api/notifications/test",
      body: { type: "webhook", config: { url: "https://hooks.example.com/ops", headers: { "X-Team": "ops" }, secret: "whsec_0123456789abcdef" } },
    });

    await user.click(within(dialog).getByRole("switch", { name: /Default/ }));
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(2));
    expect(writes(calls)[1]).toEqual({
      method: "POST",
      url: "/api/notifications/channels",
      body: {
        name: "Ops",
        type: "webhook",
        config: { url: "https://hooks.example.com/ops", headers: { "X-Team": "ops" }, secret: "whsec_0123456789abcdef" },
        is_default: true,
        enabled: true,
      },
    });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(screen.getByText("Ops").closest("tr")).toHaveTextContent("Default");
  });

  it("edits a channel with its saved secret kept, and tests the edit before saving", async () => {
    const calls = mockBackend([OPS]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Actions for Ops" }));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit Ops" });
    expect(within(dialog).queryByRole("radiogroup")).not.toBeInTheDocument();
    expect(within(dialog).getByLabelText("URL")).toHaveValue("https://hooks.example.com/ops");
    expect(within(dialog).getByLabelText("Headers")).toHaveValue("X-Team: ops");
    expect(within(dialog).getByLabelText("Signing secret")).toHaveValue("");
    expect(within(dialog).getByText("A secret is saved (whs…cdef). Leave this empty to keep it.")).toBeInTheDocument();

    await user.clear(within(dialog).getByLabelText("URL"));
    await user.type(within(dialog).getByLabelText("URL"), "https://hooks.example.com/new");
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));
    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("The test message is sent."));
    // The secret is left out, and channel_id tells the backend whose to use.
    expect(writes(calls)[0].body).toEqual({
      type: "webhook",
      config: { url: "https://hooks.example.com/new", headers: { "X-Team": "ops" } },
      channel_id: 1,
    });

    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(2));
    expect(writes(calls)[1]).toMatchObject({
      method: "PATCH",
      url: "/api/notifications/channels/1",
      body: { config: { url: "https://hooks.example.com/new", headers: { "X-Team": "ops" } } },
    });
  });

  it("removes a saved secret only when asked", async () => {
    const calls = mockBackend([OPS]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Actions for Ops" }));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit Ops" });
    await user.click(within(dialog).getByRole("switch", { name: "Remove the saved secret" }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toMatchObject({ config: { url: "https://hooks.example.com/ops", secret: "" } });
  });

  it("adds a Discord channel with a role mention", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: /Discord channel/ }));
    await user.type(within(dialog).getByLabelText("Name"), "Team chat");

    // A new channel needs a URL, and only a Discord webhook's.
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText("Enter the webhook URL.")).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Webhook URL"), "https://hooks.example.com/ops");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText(/Enter a Discord webhook URL/)).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(dialog).getByLabelText("Webhook URL"));
    await user.type(within(dialog).getByLabelText("Webhook URL"), "https://discord.com/api/webhooks/123/tok-en");
    await pickOption(user, within(dialog).getByLabelText("Mention"), "A role");
    await user.type(within(dialog).getByLabelText("Role ID"), "987654321012345678");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toEqual({
      method: "POST",
      url: "/api/notifications/channels",
      body: {
        name: "Team chat",
        type: "discord",
        config: { url: "https://discord.com/api/webhooks/123/tok-en", mention: "987654321012345678" },
        is_default: false,
        enabled: true,
      },
    });
  });

  it("edits a Discord channel with its saved URL kept", async () => {
    const chat: Channel = { ...OPS, id: 3, name: "Chat", type: "discord", config: { url: "…abcd", mention: "@here" } };
    const calls = mockBackend([chat]);
    const { user } = renderWithProviders(<Channels />);

    expect((await screen.findByText("Chat")).closest("tr")).toHaveTextContent("…abcd");
    await user.click(screen.getByRole("button", { name: "Actions for Chat" }));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit Chat" });
    expect(within(dialog).getByLabelText("Webhook URL")).toHaveValue("");
    expect(within(dialog).getByText("A webhook URL is saved (…abcd). Leave this empty to keep it.")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Mention")).toHaveTextContent("@here");

    await user.type(within(dialog).getByLabelText("Sender name"), "Status bot");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toMatchObject({
      method: "PATCH",
      url: "/api/notifications/channels/3",
      body: { config: { username: "Status bot", mention: "@here" } },
    });
  });

  it("adds a Slack channel", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: /Slack channel/ }));
    await user.type(within(dialog).getByLabelText("Name"), "Ops room");

    // A new channel needs a URL, and only a Slack incoming webhook's.
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText("Enter the webhook URL.")).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Webhook URL"), "https://hooks.slack.com/workflows/T1/A2/3/x");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText(/Enter a Slack webhook URL/)).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(dialog).getByLabelText("Webhook URL"));
    await user.type(within(dialog).getByLabelText("Webhook URL"), "https://hooks.slack.com/services/T01/B02/abc123");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toEqual({
      method: "POST",
      url: "/api/notifications/channels",
      body: {
        name: "Ops room",
        type: "slack",
        config: { url: "https://hooks.slack.com/services/T01/B02/abc123" },
        is_default: false,
        enabled: true,
      },
    });
  });

  it("edits a Slack channel with its saved URL kept", async () => {
    const room: Channel = { ...OPS, id: 4, name: "Room", type: "slack", config: { url: "…c123" } };
    const calls = mockBackend([room]);
    const { user } = renderWithProviders(<Channels />);

    expect((await screen.findByText("Room")).closest("tr")).toHaveTextContent("…c123");
    await user.click(screen.getByRole("button", { name: "Actions for Room" }));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit Room" });
    expect(within(dialog).getByLabelText("Webhook URL")).toHaveValue("");
    expect(within(dialog).getByText("A webhook URL is saved (…c123). Leave this empty to keep it.")).toBeInTheDocument();

    await user.clear(within(dialog).getByLabelText("Name"));
    await user.type(within(dialog).getByLabelText("Name"), "War room");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toMatchObject({ method: "PATCH", url: "/api/notifications/channels/4", body: { name: "War room", config: {} } });
  });

  it("adds a Telegram channel, and shows Telegram's error when its test fails", async () => {
    const calls = mockBackend([], { ok: false, error: "status 401: Unauthorized" });
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: /Telegram chat/ }));
    await user.type(within(dialog).getByLabelText("Name"), "On call");

    // A new channel needs a token and a chat, in Telegram's formats.
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));
    expect(await within(dialog).findByText("Enter the bot token.")).toBeInTheDocument();
    expect(within(dialog).getByText("Enter the chat ID.")).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Bot token"), "not-a-token");
    await user.type(within(dialog).getByLabelText("Chat ID"), "https://t.me/ops");
    await user.type(within(dialog).getByLabelText("Topic ID"), "0");
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));
    expect(await within(dialog).findByText(/Enter the token @BotFather gave the bot/)).toBeInTheDocument();
    expect(within(dialog).getByText(/Enter a chat ID, such as/)).toBeInTheDocument();
    expect(within(dialog).getByText("Enter the topic's ID: digits only.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    const token = "123456789:AAHdqTcvCH1vGWJxfSeofSAs0K5PALDsaw";
    await user.clear(within(dialog).getByLabelText("Bot token"));
    await user.type(within(dialog).getByLabelText("Bot token"), token);
    await user.clear(within(dialog).getByLabelText("Chat ID"));
    await user.type(within(dialog).getByLabelText("Chat ID"), "-1001234567890");
    await user.clear(within(dialog).getByLabelText("Topic ID"));
    await user.type(within(dialog).getByLabelText("Topic ID"), "42");
    await user.click(within(dialog).getByRole("switch", { name: /Send silently/ }));
    await user.click(within(dialog).getByRole("button", { name: "Send test" }));

    await waitFor(() => expect(toastError).toHaveBeenCalled());
    expect(toastError).toHaveBeenCalledWith("The test message wasn't delivered.", { description: "status 401: Unauthorized" });
    const config = { bot_token: token, chat_id: "-1001234567890", message_thread_id: 42, silent: true };
    expect(writes(calls)[0]).toEqual({ method: "POST", url: "/api/notifications/test", body: { type: "telegram", config } });

    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(2));
    expect(writes(calls)[1]).toEqual({
      method: "POST",
      url: "/api/notifications/channels",
      body: { name: "On call", type: "telegram", config, is_default: false, enabled: true },
    });
  });

  it("edits a Telegram channel with its saved token kept", async () => {
    const chat: Channel = {
      ...OPS,
      id: 4,
      name: "On call",
      type: "telegram",
      config: { bot_token: "123…Dsaw", chat_id: "@statusly_ops", message_thread_id: 42, silent: true },
    };
    const calls = mockBackend([chat]);
    const { user } = renderWithProviders(<Channels />);

    expect((await screen.findByText("On call")).closest("tr")).toHaveTextContent("@statusly_ops");
    await user.click(screen.getByRole("button", { name: "Actions for On call" }));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit On call" });
    expect(within(dialog).getByLabelText("Bot token")).toHaveValue("");
    expect(within(dialog).getByText("A bot token is saved (123…Dsaw). Leave this empty to keep it.")).toBeInTheDocument();
    expect(within(dialog).getByLabelText("Topic ID")).toHaveValue("42");

    await user.clear(within(dialog).getByLabelText("Topic ID"));
    await user.click(within(dialog).getByRole("switch", { name: /Send silently/ }));
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    // The token is left out, so the saved one stays; the topic and silent
    // flag are gone.
    expect(writes(calls)[0]).toMatchObject({ method: "PATCH", url: "/api/notifications/channels/4" });
    expect(writes(calls)[0].body).toHaveProperty("config", { chat_id: "@statusly_ops" });
  });

  it("adds an ntfy channel with a token, a priority and tags", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: /^ntfy/ }));
    await user.type(within(dialog).getByLabelText("Name"), "Phones");
    expect(within(dialog).getByLabelText("Server URL")).toHaveValue("https://ntfy.sh");

    // A topic is required, and a token once the login asks for one.
    await user.type(within(dialog).getByLabelText("Topic"), "status/alerts");
    await pickOption(user, within(dialog).getByLabelText("Login"), "Access token");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText("Use at most 64 letters, digits, - and _.")).toBeInTheDocument();
    expect(within(dialog).getByText("Enter the token.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(dialog).getByLabelText("Topic"));
    await user.type(within(dialog).getByLabelText("Topic"), "status-alerts");
    await user.type(within(dialog).getByLabelText("Access token"), "tk_abc123");
    await pickOption(user, within(dialog).getByLabelText("Priority when a monitor goes down"), "5 – Max");
    await user.type(within(dialog).getByLabelText("Tags"), "prod{Enter}");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toEqual({
      name: "Phones",
      type: "ntfy",
      config: { server: "https://ntfy.sh", topic: "status-alerts", token: "tk_abc123", down_priority: 5, up_priority: 3, tags: ["prod"] },
      is_default: false,
      enabled: true,
    });
  });

  it("switches an ntfy channel from its saved token to a username and password", async () => {
    const phones: Channel = {
      ...OPS,
      id: 4,
      name: "Phones",
      type: "ntfy",
      config: { server: "https://ntfy.example.com", topic: "alerts", token: "…abcd", down_priority: 4, up_priority: 3 },
    };
    const calls = mockBackend([phones]);
    const { user } = renderWithProviders(<Channels />);

    expect((await screen.findByText("Phones")).closest("tr")).toHaveTextContent("ntfy.example.com/alerts");
    await user.click(screen.getByRole("button", { name: "Actions for Phones" }));
    await user.click(screen.getByRole("menuitem", { name: "Edit" }));
    const dialog = await screen.findByRole("dialog", { name: "Edit Phones" });
    expect(within(dialog).getByLabelText("Login")).toHaveTextContent("Access token");
    expect(within(dialog).getByText("A token is saved (…abcd). Leave this empty to keep it.")).toBeInTheDocument();

    await pickOption(user, within(dialog).getByLabelText("Login"), "Username and password");
    await user.type(within(dialog).getByLabelText("Username"), "ops");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));
    expect(await within(dialog).findByText("Enter the password.")).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Password"), "s3cret");
    await user.click(within(dialog).getByRole("button", { name: "Save" }));

    // The saved token is removed, as the channel logs in another way now.
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toMatchObject({ method: "PATCH", url: "/api/notifications/channels/4" });
    expect(writes(calls)[0].body).toHaveProperty("config", {
      server: "https://ntfy.example.com",
      topic: "alerts",
      token: "",
      username: "ops",
      password: "s3cret",
      down_priority: 4,
      up_priority: 3,
    });
  });

  it("adds a Gotify channel", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: /^Gotify/ }));
    await user.type(within(dialog).getByLabelText("Name"), "Home server");

    // The token belongs in its own field, not in the server's URL.
    await user.type(within(dialog).getByLabelText("Server URL"), "https://gotify.example.com/?token=AbC");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText(/Enter the server's URL/)).toBeInTheDocument();
    expect(within(dialog).getByText("Enter the token.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(dialog).getByLabelText("Server URL"));
    await user.type(within(dialog).getByLabelText("Server URL"), "https://gotify.example.com");
    await user.type(within(dialog).getByLabelText("App token"), "gtfya.Qm9ndXNUb2tlbg");
    await user.clear(within(dialog).getByLabelText("Priority when a monitor goes down"));
    await user.type(within(dialog).getByLabelText("Priority when a monitor goes down"), "11");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText("Use 0 to 10.")).toBeInTheDocument();

    await user.clear(within(dialog).getByLabelText("Priority when a monitor goes down"));
    await user.type(within(dialog).getByLabelText("Priority when a monitor goes down"), "10");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0].body).toEqual({
      name: "Home server",
      type: "gotify",
      config: { server: "https://gotify.example.com", token: "gtfya.Qm9ndXNUb2tlbg", down_priority: 10, up_priority: 5 },
      is_default: false,
      enabled: true,
    });
  });

  it("deletes a channel after asking", async () => {
    const calls = mockBackend([OPS]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Actions for Ops" }));
    await user.click(screen.getByRole("menuitem", { name: "Delete" }));
    const confirm = await screen.findByRole("alertdialog", { name: "Delete Ops?" });
    expect(writes(calls)).toEqual([]);
    await user.click(within(confirm).getByRole("button", { name: "Delete" }));

    await waitFor(() => expect(writes(calls)).toEqual([{ method: "DELETE", url: "/api/notifications/channels/1", body: undefined }]));
    expect(await screen.findByText("No channels yet.")).toBeInTheDocument();
  });

  it("adds an email channel with its addresses as a list", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: /Email/ }));
    await user.type(within(dialog).getByLabelText("Name"), "Ops mail");
    await user.type(within(dialog).getByLabelText("Recipients"), "ops@example.com, OPS@example.com");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText("Enter each address once.")).toBeInTheDocument();

    await user.clear(within(dialog).getByLabelText("Recipients"));
    await user.type(within(dialog).getByLabelText("Recipients"), "ops@example.com{Enter}not an address");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    expect(await within(dialog).findByText("Enter email addresses such as ops@example.com, one per line.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.clear(within(dialog).getByLabelText("Recipients"));
    await user.type(within(dialog).getByLabelText("Recipients"), "ops@example.com{Enter}ann@example.com, ");
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));
    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toEqual({
      method: "POST",
      url: "/api/notifications/channels",
      body: { name: "Ops mail", type: "email", config: { to: ["ops@example.com", "ann@example.com"] }, is_default: false, enabled: true },
    });
    expect((await screen.findByText("Ops mail")).closest("tr")).toHaveTextContent("ops@example.com +1");
  });

  it("explains why email can't be picked before it is set up", async () => {
    mockBackend([], { ok: true }, { webhook: true, email: false });
    const { user } = renderWithProviders(<Channels />);

    await user.click(await screen.findByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    const radio = within(dialog).getByRole("radio", { name: /Email/ });
    await waitFor(() => expect(radio).toBeDisabled());
    expect(within(dialog).getByText(/Email isn't set up yet\. An admin fills in the SMTP server/)).toBeInTheDocument();
    expect(within(dialog).getByRole("radio", { name: /Generic webhook/ })).toBeChecked();
  });

  it("adds a web push channel for the people picked", async () => {
    const phones: Channel = { ...OPS, id: 4, name: "Admin phones", type: "webpush", config: { user_ids: [] } };
    const calls = mockBackend([phones]);
    const { user } = renderWithProviders(<Channels />);

    expect((await screen.findByText("Admin phones")).closest("tr")).toHaveTextContent("All admins");
    await user.click(screen.getByRole("button", { name: "Add channel" }));
    const dialog = screen.getByRole("dialog");
    await user.click(within(dialog).getByRole("radio", { name: /Web push/ }));
    expect(within(dialog).getByText(/With nobody picked, every admin gets them\./)).toBeInTheDocument();
    await user.type(within(dialog).getByLabelText("Name"), "On call");

    const ann = await within(dialog).findByRole("checkbox", { name: /ann@example\.com/ });
    expect(within(dialog).getByText("ann@example.com").closest("label")).toHaveTextContent("No devices");
    expect(within(dialog).getByText("admin@example.com").closest("label")).toHaveTextContent("Admin2 devices");
    await user.click(ann);
    await user.click(within(dialog).getByRole("checkbox", { name: /bob@example\.com/ }));
    await user.click(within(dialog).getByRole("button", { name: "Add channel" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(writes(calls)[0]).toEqual({
      method: "POST",
      url: "/api/notifications/channels",
      body: { name: "On call", type: "webpush", config: { user_ids: [2, 3] }, is_default: false, enabled: true },
    });
    expect((await screen.findByText("On call")).closest("tr")).toHaveTextContent("2 people");
  });
});
