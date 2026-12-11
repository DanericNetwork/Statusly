// Server code (proxy.ts and the public status pages) reaches the backend
// directly, not through Caddy. Read at run time, so one image fits every
// deploy.
export const BACKEND_URL = process.env.BACKEND_URL ?? "http://localhost:8080";

// The visitor's address for a request to the backend on their behalf, so
// its per-IP rate limits count the visitor rather than this server. Caddy
// sends exactly one X-Forwarded-For entry and the backend reads the last
// one, so the last entry is passed on.
export function forwardedFor(incoming: Headers): Record<string, string> {
  const last = incoming.get("x-forwarded-for")?.split(",").pop()?.trim();
  return last ? { "X-Forwarded-For": last } : {};
}
