import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { renderWithProviders } from "@/test/render";

import { EditLink } from "./edit-link";

function mockBackend(status: number, body: unknown) {
  const fetchMock = vi.fn(async (_url: string) => new Response(JSON.stringify(body), { status }));
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const PAGES = { status_pages: [{ id: 3, slug: "other" }, { id: 7, slug: "acme" }] };

afterEach(() => vi.unstubAllGlobals());

describe("EditLink", () => {
  it("takes someone signed in to the editor of this page", async () => {
    const fetchMock = mockBackend(200, PAGES);
    renderWithProviders(<EditLink slug="acme" />);
    expect(await screen.findByRole("link", { name: "Edit status page" })).toHaveAttribute("href", "/status-pages/7");
    expect(fetchMock.mock.calls[0][0]).toBe("/api/status-pages");
  });

  it.each([
    ["to a visitor", 401, { error: { code: "unauthenticated", message: "Sign in first." } }],
    ["when the backend fails", 503, { error: { code: "unavailable", message: "Try again." } }],
    ["for a page that isn't in the list", 200, { status_pages: [{ id: 3, slug: "other" }] }],
  ])("shows nothing %s", async (_name, status, body) => {
    const fetchMock = mockBackend(status, body);
    const { container } = renderWithProviders(<EditLink slug="acme" />);
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
    await new Promise((done) => setTimeout(done));
    expect(container.querySelector("a")).toBeNull();
  });
});
