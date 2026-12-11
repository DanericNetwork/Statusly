import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { PushDevice } from "@/lib/push";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { PushDevices } from "./push-devices";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const KEY = Uint8Array.from({ length: 65 }, (_, i) => (i === 0 ? 4 : i));
const VAPID_KEY = Buffer.from(KEY).toString("base64url");
const OLD_KEY = Uint8Array.from({ length: 65 }, (_, i) => (i === 0 ? 4 : 255 - i));
const ENDPOINT = "https://push.example.com/send/this-browser";
const CHROME_MAC =
  "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36";
const FIREFOX_WINDOWS = "Mozilla/5.0 (Windows NT 10.0; Win64; x64; rv:133.0) Gecko/20100101 Firefox/133.0";
const IPHONE_SAFARI =
  "Mozilla/5.0 (iPhone; CPU iPhone OS 18_1 like Mac OS X) AppleWebKit/605.1.15 (KHTML, like Gecko) Version/18.1 Mobile/15E148 Safari/604.1";

const device = (id: number, endpoint: string, user_agent: string): PushDevice => ({
  id,
  endpoint,
  user_agent,
  created_at: "2026-12-01T10:00:00Z",
});
const FIREFOX = device(1, "https://push.example.com/send/firefox", FIREFOX_WINDOWS);

type Call = { method: string; url: string; body: unknown };

// The backend with `stored` devices. A subscription it stores is this
// browser's, Chrome on macOS.
function mockBackend(stored: PushDevice[]) {
  let devices = [...stored];
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/push/vapid-key") return json(200, { public_key: VAPID_KEY });
      if (method === "POST") {
        const saved = device(9, body.endpoint, CHROME_MAC);
        devices = [saved, ...devices.filter((d) => d.endpoint !== saved.endpoint)];
        return json(201, { subscription: saved });
      }
      if (method === "DELETE") {
        devices = devices.filter((d) => url !== `/api/push/subscriptions/${d.id}`);
        return new Response(null, { status: 204 });
      }
      return json(200, { subscriptions: devices });
    }),
  );
  return calls;
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET");

function setNavigator(name: string, value: unknown) {
  Object.defineProperty(navigator, name, { configurable: true, value });
}

// A browser with push. `permission` is where Notification starts, `answer`
// what the permission question gets, and `key` the applicationServerKey of
// a subscription this browser already has.
function stubPush({ permission = "default", answer = "granted", key }: { permission?: string; answer?: string; key?: Uint8Array } = {}) {
  const subscription = (applicationServerKey: Uint8Array) => {
    const sub = {
      endpoint: ENDPOINT,
      options: { applicationServerKey: applicationServerKey.slice().buffer },
      toJSON: () => ({ endpoint: ENDPOINT, expirationTime: null, keys: { p256dh: "BPk-key", auth: "auth-secret" } }),
      unsubscribe: vi.fn(async () => {
        current = null;
        return true;
      }),
    };
    return sub;
  };
  let current: ReturnType<typeof subscription> | null = key ? subscription(key) : null;
  const existing = current;
  const pushManager = {
    getSubscription: vi.fn(async () => current),
    subscribe: vi.fn(async (options: { applicationServerKey: Uint8Array }) => {
      current = subscription(options.applicationServerKey);
      return current;
    }),
  };
  const registration = { pushManager };
  setNavigator("serviceWorker", { ready: Promise.resolve(registration), getRegistration: async () => registration });
  vi.stubGlobal("PushManager", class {});
  const requestPermission = vi.fn(async () => answer);
  vi.stubGlobal("Notification", { permission, requestPermission });
  return { pushManager, requestPermission, existing, current: () => current };
}

beforeEach(() => resetCsrfToken());
afterEach(() => {
  Reflect.deleteProperty(navigator, "serviceWorker");
  Reflect.deleteProperty(navigator, "userAgent");
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("PushDevices", () => {
  it("turns push on for this device and lists it", async () => {
    const calls = mockBackend([FIREFOX]);
    const push = stubPush();
    const { user } = renderWithProviders(<PushDevices />);

    expect(await screen.findByText("Firefox on Windows")).toBeInTheDocument();
    expect(screen.getByText("Added Dec 1, 2026")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Enable push on this device" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Push notifications are on for this device."));
    expect(push.requestPermission).toHaveBeenCalled();
    expect(push.pushManager.subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: KEY });
    expect(writes(calls)).toEqual([
      {
        method: "POST",
        url: "/api/push/subscriptions",
        body: { endpoint: ENDPOINT, expirationTime: null, keys: { p256dh: "BPk-key", auth: "auth-secret" } },
      },
    ]);

    const mine = (await screen.findByText("Chrome on macOS")).closest("li")!;
    expect(mine).toHaveTextContent("This device");
    expect(screen.getByText("Firefox on Windows").closest("li")).not.toHaveTextContent("This device");
    expect(screen.getByText("Push notifications are on for this device.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Turn off on this device" })).toBeInTheDocument();
  });

  it("replaces a subscription made with an older key", async () => {
    const calls = mockBackend([]);
    const push = stubPush({ permission: "granted", key: OLD_KEY });
    const { user } = renderWithProviders(<PushDevices />);

    expect(await screen.findByText("No device gets push notifications yet.")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Enable push on this device" }));

    await waitFor(() => expect(writes(calls)).toHaveLength(1));
    expect(push.existing!.unsubscribe).toHaveBeenCalled();
    expect(push.pushManager.subscribe).toHaveBeenCalledWith({ userVisibleOnly: true, applicationServerKey: KEY });
    expect(await screen.findByText("Chrome on macOS")).toBeInTheDocument();
  });

  it("turns push off on this device", async () => {
    const calls = mockBackend([device(5, ENDPOINT, CHROME_MAC), FIREFOX]);
    const push = stubPush({ permission: "granted", key: KEY });
    const { user } = renderWithProviders(<PushDevices />);

    await user.click(await screen.findByRole("button", { name: "Turn off on this device" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Push notifications are off for this device."));
    expect(writes(calls)).toEqual([{ method: "DELETE", url: "/api/push/subscriptions/5", body: undefined }]);
    await waitFor(() => expect(push.existing!.unsubscribe).toHaveBeenCalled());
    expect(screen.queryByText("Chrome on macOS")).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Enable push on this device" })).toBeInTheDocument();
  });

  it("removes another device and keeps this one", async () => {
    const calls = mockBackend([device(5, ENDPOINT, CHROME_MAC), FIREFOX]);
    const push = stubPush({ permission: "granted", key: KEY });
    const { user } = renderWithProviders(<PushDevices />);

    await user.click(await screen.findByRole("button", { name: "Remove Firefox on Windows" }));

    await waitFor(() => expect(toastSuccess).toHaveBeenCalledWith("Firefox on Windows no longer gets push notifications."));
    expect(writes(calls)).toEqual([{ method: "DELETE", url: "/api/push/subscriptions/1", body: undefined }]);
    expect(screen.queryByText("Firefox on Windows")).not.toBeInTheDocument();
    expect(push.existing!.unsubscribe).not.toHaveBeenCalled();
    expect(within(screen.getByText("Chrome on macOS").closest("li")!).getByText("This device")).toBeInTheDocument();
  });

  it("says how to allow notifications once they are blocked", async () => {
    const calls = mockBackend([]);
    stubPush({ answer: "denied" });
    const { user } = renderWithProviders(<PushDevices />);

    await user.click(await screen.findByRole("button", { name: "Enable push on this device" }));

    expect(await screen.findByText(/Notifications are blocked for this site\. Allow them in the browser's site settings/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Enable push on this device" })).not.toBeInTheDocument();
    expect(writes(calls)).toEqual([]);
  });

  it("explains that iPhone has push only in the app on the Home Screen", async () => {
    mockBackend([FIREFOX]);
    // Safari in a tab: a service worker, but no push.
    setNavigator("userAgent", IPHONE_SAFARI);
    setNavigator("serviceWorker", { getRegistration: async () => undefined });
    renderWithProviders(<PushDevices />);

    expect(await screen.findByText("Firefox on Windows")).toBeInTheDocument();
    expect(screen.getByText(/only in the app added to the Home Screen, on iOS 16\.4 or later\. In Safari, tap Share/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Enable push on this device" })).not.toBeInTheDocument();
  });
});
