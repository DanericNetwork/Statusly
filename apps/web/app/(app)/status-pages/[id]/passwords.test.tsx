import { screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { resetCsrfToken } from "@/lib/session";
import type { StatusPage, StatusPagePassword } from "@/lib/status-pages";
import { renderWithProviders } from "@/test/render";

import { PagePasswords } from "./passwords";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const PAGE: StatusPage = {
  id: 1,
  slug: "acme",
  title: "Acme Cloud",
  description: "",
  style: "bars",
  accent_color: null,
  theme: "auto",
  show_uptime: true,
  show_response_times: false,
  history_days: 90,
  header_html: "",
  footer_html: "",
  published: true,
  noindex: false,
  password_protected: true,
  custom_css: "",
  allow_external_resources: false,
  logo: null,
  favicon: null,
  created_at: "2026-12-01T10:00:00Z",
  updated_at: "2026-12-01T10:00:00Z",
};

const CUSTOMERS: StatusPagePassword = {
  id: 7,
  label: "Customers",
  password: "s3cret&more",
  created_at: "2026-12-01T10:00:00Z",
  last_used_at: null,
};

type Call = { method: string; url: string; body: unknown };

// The backend with `passwords` stored. POST refuses the password "taken!"
// with a 422, and anything once the page is full with a 409.
function mockBackend(passwords: StatusPagePassword[], { full = false } = {}) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init: RequestInit = {}) => {
      const method = init.method ?? "GET";
      const body = typeof init.body === "string" ? JSON.parse(init.body) : undefined;
      calls.push({ method, url, body });
      const json = (status: number, b: unknown) => new Response(JSON.stringify(b), { status });
      if (url === "/api/auth/csrf") return json(200, { csrf_token: "csrf" });
      if (url === "/api/status-pages/1/passwords" && method === "GET") return json(200, { passwords });
      if (url === "/api/status-pages/1/passwords" && method === "POST") {
        if (full) return json(409, { error: "This page has too many passwords.", code: "too_many_passwords" });
        if (body.password === "taken!") {
          return json(422, { error: "Check the highlighted fields.", fields: { password: "Another password of this page is the same." } });
        }
        return json(201, { password: { id: 8, ...body, created_at: "2026-12-13T10:00:00Z", last_used_at: null } });
      }
      if (url === "/api/status-pages/1/passwords/7" && method === "DELETE") return new Response(null, { status: 204 });
      return json(404, { error: "not found" });
    }),
  );
  return calls;
}

const writes = (calls: Call[]) => calls.filter((c) => c.method !== "GET" && c.url !== "/api/auth/csrf");

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockClear();
  toastError.mockClear();
});

describe("PagePasswords", () => {
  it("lists the passwords masked, shows one on request, and copies its share link", async () => {
    mockBackend([CUSTOMERS, { ...CUSTOMERS, id: 9, label: "Partners", password: "partner-pw", last_used_at: "2026-12-13T09:00:00Z" }]);
    const { user } = renderWithProviders(<PagePasswords page={PAGE} />);

    const row = (await screen.findByText("Customers", { selector: "li p" })).closest("li")!;
    expect(within(row).getByText(/Last used: Never/)).toBeInTheDocument();
    expect(within(row).queryByText("s3cret&more")).not.toBeInTheDocument();
    expect(screen.queryByText("Nobody can open this page until you add a password.")).not.toBeInTheDocument();

    await user.click(within(row).getByRole("button", { name: "Show the password for Customers" }));
    expect(within(row).getByText("s3cret&more")).toBeInTheDocument();
    await user.click(within(row).getByRole("button", { name: "Hide the password for Customers" }));
    expect(within(row).queryByText("s3cret&more")).not.toBeInTheDocument();

    await user.click(within(row).getByRole("button", { name: "Copy the share link for Customers" }));
    await expect(navigator.clipboard.readText()).resolves.toBe("http://localhost:3000/status/acme?password=s3cret%26more");
    expect(toastSuccess).toHaveBeenCalled();
  });

  it("adds a password with Enter and shows its share link", async () => {
    const calls = mockBackend([]);
    const { user } = renderWithProviders(<PagePasswords page={PAGE} />);
    expect(await screen.findByText("Nobody can open this page until you add a password.")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Add password" }));
    expect(screen.getByText("Enter a label, such as who the password is for.")).toBeInTheDocument();
    expect(writes(calls)).toEqual([]);

    await user.type(screen.getByLabelText("Label"), "Customers");
    await user.type(screen.getByLabelText("Password"), "open sesame{Enter}");
    expect(await screen.findByText("Password for Customers added")).toBeInTheDocument();
    expect(writes(calls)).toEqual([
      { method: "POST", url: "/api/status-pages/1/passwords", body: { label: "Customers", password: "open sesame" } },
    ]);
    expect(screen.getByDisplayValue("http://localhost:3000/status/acme?password=open%20sesame")).toBeInTheDocument();
    expect(screen.getByText("Customers", { selector: "li p" })).toBeInTheDocument();
    expect(screen.queryByText("Nobody can open this page until you add a password.")).not.toBeInTheDocument();
  });

  it("generates a password", async () => {
    mockBackend([]);
    const { user } = renderWithProviders(<PagePasswords page={PAGE} />);
    await screen.findByText("No passwords yet.");
    await user.click(screen.getByRole("button", { name: "Generate" }));
    expect((screen.getByLabelText("Password") as HTMLInputElement).value).toMatch(/^[a-hjkmnp-zA-HJ-NP-Z2-9]{16}$/);
  });

  it("shows the backend's problems under the fields, and the limit", async () => {
    mockBackend([]);
    const { user } = renderWithProviders(<PagePasswords page={PAGE} />);
    await screen.findByText("No passwords yet.");

    await user.type(screen.getByLabelText("Label"), "Customers");
    await user.type(screen.getByLabelText("Password"), "short");
    await user.click(screen.getByRole("button", { name: "Add password" }));
    expect(screen.getByText("Use 6 to 128 characters.")).toBeInTheDocument();

    await user.clear(screen.getByLabelText("Password"));
    await user.type(screen.getByLabelText("Password"), "taken!");
    await user.click(screen.getByRole("button", { name: "Add password" }));
    expect(await screen.findByText("Another password of this page is the same.")).toBeInTheDocument();
    expect(screen.getByLabelText("Password")).toHaveAttribute("aria-invalid", "true");

    mockBackend([], { full: true });
    await user.clear(screen.getByLabelText("Password"));
    await user.type(screen.getByLabelText("Password"), "another one");
    await user.click(screen.getByRole("button", { name: "Add password" }));
    expect(await screen.findByText("A page can have at most 50 passwords. Delete one first.")).toBeInTheDocument();
  });

  it("deletes a password once confirmed", async () => {
    const calls = mockBackend([CUSTOMERS]);
    const { user } = renderWithProviders(<PagePasswords page={PAGE} />);

    const row = (await screen.findByText("Customers", { selector: "li p" })).closest("li")!;
    await user.click(within(row).getByRole("button", { name: "Delete" }));
    await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(screen.queryByText("Customers", { selector: "li p" })).not.toBeInTheDocument());
    expect(writes(calls)).toEqual([{ method: "DELETE", url: "/api/status-pages/1/passwords/7", body: undefined }]);
    expect(toastSuccess).toHaveBeenCalledWith("The password for Customers is deleted.");
    expect(screen.getByText("Nobody can open this page until you add a password.")).toBeInTheDocument();
  });

  it("says the passwords don't apply while the page isn't protected", async () => {
    mockBackend([CUSTOMERS]);
    renderWithProviders(<PagePasswords page={{ ...PAGE, password_protected: false }} />);
    expect(await screen.findByText("These passwords don't apply yet")).toBeInTheDocument();
  });
});
