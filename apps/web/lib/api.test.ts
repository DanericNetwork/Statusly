import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError, request } from "./api";

function mockFetch(status: number, body: string) {
  const fetchMock = vi.fn().mockResolvedValue(new Response(body, { status }));
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("request", () => {
  it("sends JSON and returns the parsed answer", async () => {
    const fetchMock = mockFetch(200, JSON.stringify({ id: 1 }));

    await expect(request("POST", "/api/items", { "X-Test": "1" }, { name: "a" })).resolves.toEqual({ id: 1 });
    expect(fetchMock).toHaveBeenCalledWith("/api/items", {
      method: "POST",
      headers: { Accept: "application/json", "Content-Type": "application/json", "X-Test": "1" },
      credentials: "same-origin",
      cache: "no-store",
      body: JSON.stringify({ name: "a" }),
    });
  });

  it("sends no body or Content-Type without a body", async () => {
    const fetchMock = mockFetch(200, "{}");

    await request("GET", "/api/items");
    const init = fetchMock.mock.calls[0][1];
    expect(init.body).toBeUndefined();
    expect(init.headers).toEqual({ Accept: "application/json" });
  });

  it("throws ApiError with the backend's message and body", async () => {
    mockFetch(422, JSON.stringify({ error: "invalid input", fields: { name: "required" } }));

    const err = await request("POST", "/api/items", {}, {}).catch((e: unknown) => e);
    expect(err).toBeInstanceOf(ApiError);
    expect(err).toMatchObject({
      message: "invalid input",
      status: 422,
      body: { error: "invalid input", fields: { name: "required" } },
    });
  });

  it("falls back to the HTTP status when the answer is not JSON", async () => {
    mockFetch(502, "Bad Gateway");

    await expect(request("GET", "/api/items")).rejects.toMatchObject({ message: "HTTP 502", status: 502, body: {} });
  });
});
