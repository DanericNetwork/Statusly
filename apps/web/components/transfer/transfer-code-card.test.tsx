import { screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SessionContext, type Session } from "@/components/app-shell/session-context";
import { NOT_MOVING, type MoveState } from "@/lib/move";
import { resetCsrfToken } from "@/lib/session";
import { CODE_URL, type TransferCodeStatus } from "@/lib/transfer";
import { renderWithProviders } from "@/test/render";

import { TransferCodeCard } from "./transfer-code-card";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

// The move states the card handed to the session, last one last.
const moves: MoveState[] = [];
const session = () => moves.at(-1) ?? NOT_MOVING;

function Page() {
  const [move, setMoveState] = useState<MoveState>(NOT_MOVING);
  const setMove = (m: MoveState) => {
    moves.push(m);
    setMoveState(m);
  };
  const value: Session = {
    user: { id: "1", email: "ann@example.com", role: "admin", created_at: "2026-12-12T10:00:00Z" },
    setUser: () => {},
    signOut: async () => {},
    siteName: "Statusly",
    setSiteName: () => {},
    move,
    setMove,
  };
  return (
    <SessionContext value={value}>
      <TransferCodeCard />
    </SessionContext>
  );
}

type Call = { method: string; url: string };

function mockBackend(answer: (call: Call) => { status: number; body: unknown }) {
  const calls: Call[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      const call = { method: init?.method ?? "GET", url };
      calls.push(call);
      if (url === "/api/auth/csrf") return new Response(JSON.stringify({ csrf_token: "csrf" }), { status: 200 });
      const { status, body } = answer(call);
      return new Response(JSON.stringify(body), { status });
    }),
  );
  return calls;
}

const EXPIRES = "2026-12-12T11:00:00Z";
const POLL = { timeout: 4000 };

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockReset();
  toastError.mockReset();
  moves.length = 0;
});

describe("TransferCodeCard", () => {
  it("creates a code, shows it once and follows the transfer", async () => {
    let status: TransferCodeStatus = { state: "none" };
    let move: MoveState = NOT_MOVING;
    const calls = mockBackend(({ method, url }) => {
      if (url === "/api/move") return { status: 200, body: move };
      if (url === CODE_URL && method === "POST") {
        status = { state: "ready", expires_at: EXPIRES };
        return { status: 200, body: { ...status, code: "ST1.secret-code" } };
      }
      return { status: 200, body: status };
    });
    const { user } = renderWithProviders(<Page />);

    await user.click(await screen.findByRole("button", { name: "Create transfer code" }));
    expect(await screen.findByText("ST1.secret-code")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "POST" && c.url === CODE_URL)).toBe(true);

    // The new server starts the transfer: move mode is on.
    status = { state: "sending", sent_bytes: 3_000_000, deadline: EXPIRES };
    move = { moving: true, since: EXPIRES };
    expect(await screen.findByText("Sending to the new server… 3 MB", {}, POLL)).toBeInTheDocument();
    expect(screen.queryByText("ST1.secret-code")).not.toBeInTheDocument();
    await waitFor(() => expect(session().moving).toBe(true));

    status = { state: "done", new_url: "https://new.example.com" };
    move = { moving: true, since: EXPIRES, moved_to: "https://new.example.com" };
    expect(await screen.findByRole("link", { name: "https://new.example.com" }, POLL)).toBeInTheDocument();
    await waitFor(() => expect(session().moved_to).toBe("https://new.example.com"));
  });

  it("doesn't name its own address when the new server kept it", async () => {
    mockBackend(({ url }) =>
      url === "/api/move"
        ? { status: 200, body: { moving: true, since: EXPIRES, moved_to: "https://status.example.com", same_url: true } }
        : { status: 200, body: { state: "done", new_url: "https://status.example.com", same_url: true } },
    );
    renderWithProviders(<Page />);

    expect(await screen.findByText("Moved. The new server keeps this address.")).toBeInTheDocument();
    expect(screen.getByText(/Switch the DNS to the new server: agents reconnect by themselves/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "https://status.example.com" })).not.toBeInTheDocument();
  });

  it("says when the public URL is missing", async () => {
    mockBackend(({ method }) =>
      method === "POST" ? { status: 409, body: { error: "x", code: "no_public_url" } } : { status: 200, body: { state: "none" } },
    );
    const { user } = renderWithProviders(<Page />);
    await user.click(await screen.findByRole("button", { name: "Create transfer code" }));
    await waitFor(() =>
      expect(toastError).toHaveBeenCalledWith("Set this server's public URL in the settings first: the new server connects to it."),
    );
  });

  it("cancels a running transfer", async () => {
    let status: TransferCodeStatus = { state: "waiting", deadline: EXPIRES };
    const calls = mockBackend(({ method, url }) => {
      if (url === "/api/move") return { status: 200, body: NOT_MOVING };
      if (method === "DELETE") status = { state: "failed", error: "cancelled by an admin" };
      return { status: 200, body: status };
    });
    const { user } = renderWithProviders(<Page />);
    await user.click(await screen.findByRole("button", { name: "Cancel transfer" }));
    expect(await screen.findByText("cancelled by an admin")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "DELETE" && c.url === CODE_URL)).toBe(true);
  });
});
