// Writes to the backend. The backend checks every write against the CSRF
// token (double-submit): the token comes from GET /api/auth/csrf and goes
// back in the X-CSRF-Token header.

import { errorCode, request } from "./api";

// Sent on window when a write answers 401: the session ended, for example
// because the password was changed in another browser.
export const SIGNED_OUT_EVENT = "statusly:signed-out";

// Sent on window when a write answers 503 with code "moving" (lib/move):
// the move started in another tab or by another admin.
export const MOVING_EVENT = "statusly:moving";

let token: string | null = null;
let pending: Promise<string> | null = null;

// Fetches the token once and shares it between concurrent writes. A plain
// form post (such as the export download) sends it as a form field.
export function csrfToken(): Promise<string> {
  if (token) return Promise.resolve(token);
  pending ??= request<{ csrf_token: string }>("GET", "/api/auth/csrf")
    .then((answer) => {
      token = answer.csrf_token;
      return token;
    })
    .finally(() => {
      pending = null;
    });
  return pending;
}

// Forgets the token, so the next write fetches a new one. For tests.
export function resetCsrfToken() {
  token = null;
  pending = null;
}

async function send<T>(method: string, url: string, body: unknown): Promise<T> {
  return request<T>(method, url, { "X-CSRF-Token": await csrfToken() }, body);
}

// Sends a write with the CSRF token. After a CSRF 403 it fetches a new token
// and tries once more. Sign-in, sign-up and logout answer with a new token,
// which replaces the old one.
export async function change<T>(method: string, url: string, body?: unknown): Promise<T> {
  let answer: T;
  try {
    try {
      answer = await send<T>(method, url, body);
    } catch (err) {
      if (errorCode(err) !== "csrf_invalid") throw err;
      token = null;
      answer = await send<T>(method, url, body);
    }
  } catch (err) {
    if (errorCode(err) === "unauthenticated") window.dispatchEvent(new Event(SIGNED_OUT_EVENT));
    if (errorCode(err) === "moving") window.dispatchEvent(new Event(MOVING_EVENT));
    throw err;
  }

  const next = (answer as { csrf_token?: unknown } | null)?.csrf_token;
  if (typeof next === "string") token = next;
  return answer;
}
