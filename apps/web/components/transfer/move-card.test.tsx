import { screen, waitFor } from "@testing-library/react";
import { useState } from "react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { SessionContext, type Session } from "@/components/app-shell/session-context";
import { MOVE_URL, NOT_MOVING, type MoveState } from "@/lib/move";
import { resetCsrfToken } from "@/lib/session";
import { renderWithProviders } from "@/test/render";

import { ExportCard } from "./export-card";
import { MoveCard } from "./move-card";

const toastSuccess = vi.fn();
const toastError = vi.fn();
vi.mock("sonner", () => ({
  toast: { success: (...a: unknown[]) => toastSuccess(...a), error: (...a: unknown[]) => toastError(...a) },
}));

const SINCE = "2026-12-12T10:00:00Z";

// The transfer page inside a session whose move state the cards change.
function Page({ initial }: { initial: MoveState }) {
  const [move, setMove] = useState(initial);
  const session: Session = {
    user: { id: "1", email: "ann@example.com", role: "admin", created_at: SINCE },
    setUser: () => {},
    signOut: async () => {},
    siteName: "Statusly",
    setSiteName: () => {},
    move,
    setMove,
  };
  return (
    <SessionContext value={session}>
      <MoveCard />
      <ExportCard />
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

beforeEach(() => resetCsrfToken());
afterEach(() => {
  vi.unstubAllGlobals();
  toastSuccess.mockReset();
  toastError.mockReset();
});

describe("MoveCard", () => {
  it("starts the move after a confirm", async () => {
    const calls = mockBackend(() => ({ status: 200, body: { moving: true, since: SINCE } }));
    const { user } = renderWithProviders(<Page initial={NOT_MOVING} />);

    expect(screen.queryByText(/this is the final export/)).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Start move" }));
    expect(await screen.findByRole("alertdialog", { name: "Start the move?" })).toBeInTheDocument();
    expect(calls.filter((c) => c.url === MOVE_URL)).toHaveLength(0);
    await user.click(screen.getByRole("button", { name: "Start move" }));

    expect(await screen.findByRole("button", { name: "Cancel move" })).toBeInTheDocument();
    expect(calls).toContainEqual({ method: "POST", url: MOVE_URL });
    expect(screen.getByText("On")).toBeInTheDocument();
    expect(toastSuccess).toHaveBeenCalledWith("The move has started. Download the final export next.");
    // The export below is now the final one.
    expect(screen.getByText(/this is the final export/)).toBeInTheDocument();
  });

  it("does nothing when the confirm is dismissed", async () => {
    const calls = mockBackend(() => ({ status: 200, body: { moving: true, since: SINCE } }));
    const { user } = renderWithProviders(<Page initial={NOT_MOVING} />);

    await user.click(screen.getByRole("button", { name: "Start move" }));
    await user.click(await screen.findByRole("button", { name: "Not now" }));

    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(calls.filter((c) => c.url === MOVE_URL)).toHaveLength(0);
  });

  it("cancels the move", async () => {
    const calls = mockBackend(() => ({ status: 200, body: { moving: false } }));
    const { user } = renderWithProviders(<Page initial={{ moving: true, since: SINCE }} />);

    expect(screen.getByText(/Moving since/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Cancel move" }));

    expect(await screen.findByRole("button", { name: "Start move" })).toBeInTheDocument();
    expect(calls).toContainEqual({ method: "DELETE", url: MOVE_URL });
    expect(toastSuccess).toHaveBeenCalledWith("The move is cancelled. Checks and notifications resume.");
  });

  it("shows the current state when another admin got there first", async () => {
    mockBackend((call) =>
      call.method === "DELETE"
        ? { status: 409, body: { error: "No move is under way.", code: "not_moving" } }
        : { status: 200, body: { moving: false } },
    );
    const { user } = renderWithProviders(<Page initial={{ moving: true, since: SINCE }} />);

    await user.click(screen.getByRole("button", { name: "Cancel move" }));

    expect(await screen.findByRole("button", { name: "Start move" })).toBeInTheDocument();
    expect(toastError).not.toHaveBeenCalled();
  });

  it("says so when starting fails", async () => {
    mockBackend(() => ({ status: 500, body: { error: "Something went wrong. Try again." } }));
    const { user } = renderWithProviders(<Page initial={NOT_MOVING} />);

    await user.click(screen.getByRole("button", { name: "Start move" }));
    await user.click(await screen.findByRole("button", { name: "Start move" }));

    await waitFor(() => expect(toastError).toHaveBeenCalledWith("The move couldn't start. Try again."));
    expect(screen.getByRole("button", { name: "Start move" })).toBeInTheDocument();
  });

  it("checks the new server's URL, then tells agents to follow it", async () => {
    const sent: unknown[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string, init?: RequestInit) => {
        if (url === "/api/auth/csrf") return new Response(JSON.stringify({ csrf_token: "csrf" }), { status: 200 });
        const body = JSON.parse(String(init?.body)) as { url: string };
        sent.push(body);
        if (body.url === "https://wrong.example.com") {
          return new Response(JSON.stringify({ error: "not this instance", code: "identity" }), { status: 422 });
        }
        return new Response(
          JSON.stringify({ moving: true, since: SINCE, moved_to: body.url, announced_at: "2026-12-12T11:00:00Z" }),
          { status: 200 },
        );
      }),
    );
    // A direct transfer reported its URL: the form starts with it.
    const { user } = renderWithProviders(<Page initial={{ moving: true, since: SINCE, moved_to: "https://wrong.example.com" }} />);
    const field = screen.getByRole("textbox", { name: "New server's URL" });
    expect(field).toHaveValue("https://wrong.example.com");

    await user.click(screen.getByRole("button", { name: "Check and tell agents" }));
    expect(await screen.findByText(/didn't prove it is this instance/)).toBeInTheDocument();

    await user.clear(field);
    await user.type(field, "https://new.example.com");
    await user.click(screen.getByRole("button", { name: "Check and tell agents" }));

    expect(await screen.findByText(/agents are told to switch to/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "https://new.example.com" })).toHaveAttribute("href", "https://new.example.com");
    expect(screen.getByRole("button", { name: "Check and change the address" })).toBeInTheDocument();
    expect(sent).toEqual([{ url: "https://wrong.example.com" }, { url: "https://new.example.com" }]);
    expect(toastSuccess).toHaveBeenCalledWith("Agents are told to switch to the new server.");
  });

  it("says to switch the DNS when the new server kept this address", () => {
    renderWithProviders(
      <Page initial={{ moving: true, since: SINCE, moved_to: "https://status.example.com", same_url: true }} />,
    );
    expect(screen.getByText("The new server is ready at this same address.")).toBeInTheDocument();
    expect(screen.getByText(/Agents reconnect by themselves/)).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "https://status.example.com" })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox", { name: "New server's URL" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Check and tell agents" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Cancel move" })).toBeInTheDocument();
  });
});
