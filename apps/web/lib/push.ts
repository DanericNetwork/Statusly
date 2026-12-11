// Web push (internal/push): the typed client for a user's devices and the
// people a "webpush" channel can send to, and the browser side of push.
// The service worker that shows the notifications is public/sw.js.

import { request } from "./api";
import type { Role } from "./auth";
import { change } from "./session";

// A browser that gets the signed-in user's push notifications. user_agent
// is the one the browser sent when it subscribed.
export type PushDevice = {
  id: number;
  endpoint: string;
  user_agent: string;
  created_at: string;
};

// An active user a web push channel can send to, with their device count.
export type PushRecipient = {
  id: number;
  email: string;
  role: Role;
  devices: number;
};

export const pushApi = {
  // The server's VAPID public key, base64url: the applicationServerKey of
  // every subscription.
  async vapidKey(): Promise<string> {
    return (await request<{ public_key: string }>("GET", "/api/push/vapid-key")).public_key;
  },

  // The signed-in user's devices, newest first.
  async list(): Promise<PushDevice[]> {
    return (await request<{ subscriptions: PushDevice[] }>("GET", "/api/push/subscriptions")).subscriptions;
  },

  // Stores a browser's subscription for the signed-in user. An endpoint
  // stored before moves to them. A 422 has `fields`.
  async subscribe(subscription: PushSubscriptionJSON): Promise<PushDevice> {
    return (await change<{ subscription: PushDevice }>("POST", "/api/push/subscriptions", subscription)).subscription;
  },

  async remove(id: number): Promise<void> {
    await change<null>("DELETE", `/api/push/subscriptions/${id}`);
  },

  // Every active user, sorted by email.
  async recipients(): Promise<PushRecipient[]> {
    return (await request<{ users: PushRecipient[] }>("GET", "/api/push/recipients")).users;
  },
};

// Decodes base64url, with or without padding, as the VAPID key comes.
export function base64UrlToBytes(text: string): Uint8Array<ArrayBuffer> {
  const base64 = text.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(text.length / 4) * 4, "=");
  const raw = atob(base64);
  const bytes = new Uint8Array(raw.length);
  for (let i = 0; i < raw.length; i++) bytes[i] = raw.charCodeAt(i);
  return bytes;
}

// Whether this browser can get push notifications at all.
export function pushSupported(): boolean {
  return "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
}

// iPhone and iPad. iPadOS says it is a Mac, but a Mac has no touch screen.
export function isIOS(): boolean {
  const ua = navigator.userAgent;
  return /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && navigator.maxTouchPoints > 1);
}

// Whether the page runs as the installed app, not in a browser tab.
export function isStandalone(): boolean {
  return (
    window.matchMedia("(display-mode: standalone)").matches || (navigator as Navigator & { standalone?: boolean }).standalone === true
  );
}

// Why this browser can't get push notifications, or "supported". iOS has
// push only in the app added to the Home Screen.
export type PushSupport = "supported" | "ios-not-installed" | "unsupported";

export function pushSupport(): PushSupport {
  if (pushSupported()) return "supported";
  return isIOS() && !isStandalone() ? "ios-not-installed" : "unsupported";
}

// Registers public/sw.js, which shows the notifications. Failures only
// mean no push here, so they are logged and nothing more.
export function registerServiceWorker() {
  if (!("serviceWorker" in navigator)) return;
  navigator.serviceWorker.register("/sw.js", { scope: "/", updateViaCache: "none" }).catch((err: unknown) => {
    console.warn("Service worker not registered:", err);
  });
}

// This browser's push subscription, or null. It doesn't wait for the
// service worker: without a registration there is no subscription.
export async function deviceSubscription(): Promise<PushSubscription | null> {
  const registration = await navigator.serviceWorker.getRegistration("/");
  return (await registration?.pushManager.getSubscription()) ?? null;
}

function sameKey(subscription: PushSubscription, key: Uint8Array): boolean {
  const current = subscription.options.applicationServerKey;
  if (!current || current.byteLength !== key.byteLength) return false;
  const bytes = new Uint8Array(current);
  return key.every((byte, i) => byte === bytes[i]);
}

// Subscribes this browser and stores the subscription for the signed-in
// user. Notification permission must be granted first. A subscription
// made with an older VAPID key can't get pushes anymore, so it is replaced.
export async function subscribeDevice(): Promise<PushDevice> {
  const [registration, key] = await Promise.all([navigator.serviceWorker.ready, pushApi.vapidKey()]);
  const applicationServerKey = base64UrlToBytes(key);
  let subscription = await registration.pushManager.getSubscription();
  if (subscription && !sameKey(subscription, applicationServerKey)) {
    await subscription.unsubscribe();
    subscription = null;
  }
  subscription ??= await registration.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey });
  return pushApi.subscribe(subscription.toJSON());
}

// The first match wins: Android says Linux too, and most browsers say
// Safari and Chrome too.
const SYSTEMS: readonly [RegExp, string][] = [
  [/iPad/, "iPadOS"],
  [/iPhone|iPod/, "iOS"],
  [/Android/, "Android"],
  [/Windows/, "Windows"],
  [/CrOS/, "ChromeOS"],
  [/Macintosh/, "macOS"],
  [/Linux/, "Linux"],
];
const BROWSERS: readonly [RegExp, string][] = [
  [/Edg(e|A|iOS)?\//, "Edge"],
  [/OPR\//, "Opera"],
  [/SamsungBrowser\//, "Samsung Internet"],
  [/Firefox\/|FxiOS\//, "Firefox"],
  [/Chrome\/|CriOS\//, "Chrome"],
  // Apps added to the Home Screen on iOS leave "Safari" out.
  [/Safari\/|iPhone|iPad|iPod/, "Safari"],
];

// The browser and system in a user agent, such as Chrome and macOS, when
// both are known. Their names are the same in every language.
export function deviceName(userAgent: string): { browser: string; os: string } | null {
  const os = SYSTEMS.find(([pattern]) => pattern.test(userAgent))?.[1];
  const browser = BROWSERS.find(([pattern]) => pattern.test(userAgent))?.[1];
  return os && browser ? { browser, os } : null;
}
