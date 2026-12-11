// HTTP settings as forms hold them, shared by the HTTP monitor and the
// channels that send over HTTP: URLs, and request headers as "Name: value"
// lines.

// The backend's limit on a URL.
export const MAX_URL = 2048;

export function isHttpUrl(s: string): boolean {
  try {
    const u = new URL(s);
    return (u.protocol === "http:" || u.protocol === "https:") && u.host !== "";
  } catch {
    return false;
  }
}

// A server's address, the base of the requests a notification channel
// makes: http(s) with a host, and no credentials, query or fragment.
export function isServerUrl(s: string): boolean {
  if (!isHttpUrl(s) || /[?#]/.test(s)) return false;
  const u = new URL(s);
  return u.username === "" && u.password === "";
}

// Parses the lines into headers; blank lines are skipped. Returns null when
// a line has no name before a colon.
export function parseHeaders(text: string): Record<string, string> | null {
  const headers: Record<string, string> = {};
  for (const line of text.split("\n")) {
    if (line.trim() === "") continue;
    const colon = line.indexOf(":");
    const name = line.slice(0, colon).trim();
    if (colon < 0 || name === "") return null;
    headers[name] = line.slice(colon + 1).trim();
  }
  return headers;
}

// The lines for headers from the API, whose values should be strings.
export function headersText(headers: Record<string, unknown>): string {
  return Object.entries(headers)
    .map(([name, value]) => `${name}: ${typeof value === "string" ? value : ""}`)
    .join("\n");
}
