// The one fetch helper for the backend. The browser calls it at the same
// origin (/api/... through Caddy); server code uses BACKEND_URL.

export class ApiError extends Error {
  constructor(
    message: string,
    readonly status: number,
    readonly body: Record<string, unknown>,
    readonly headers: Headers = new Headers(),
  ) {
    super(message);
    this.name = "ApiError";
  }
}

// The backend's machine-readable error code, such as "csrf_invalid", if any.
export function errorCode(err: unknown): string | undefined {
  return err instanceof ApiError && typeof err.body.code === "string" ? err.body.code : undefined;
}

// The backend's per-field messages from a 422 answer, if any.
export function fieldErrors(err: unknown): Record<string, string> {
  if (!(err instanceof ApiError) || typeof err.body.fields !== "object" || err.body.fields === null) return {};
  return Object.fromEntries(
    Object.entries(err.body.fields).filter((entry): entry is [string, string] => typeof entry[1] === "string"),
  );
}

// A Blob (such as a picked file) is sent as it is, with its own type;
// anything else as JSON.
export async function request<T>(
  method: string,
  url: string,
  headers: Record<string, string> = {},
  body?: unknown,
): Promise<T> {
  const raw = body instanceof Blob;
  const res = await fetch(url, {
    method,
    headers: {
      Accept: "application/json",
      ...(body !== undefined && !raw ? { "Content-Type": "application/json" } : {}),
      ...headers,
    },
    credentials: "same-origin",
    cache: "no-store",
    body: body === undefined ? undefined : raw ? body : JSON.stringify(body),
  });
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    throw new ApiError(typeof data?.error === "string" ? data.error : `HTTP ${res.status}`, res.status, data ?? {}, res.headers);
  }
  return data as T;
}
