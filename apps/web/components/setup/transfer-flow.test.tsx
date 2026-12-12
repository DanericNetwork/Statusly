import { screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { RestoreStatus } from "@/lib/restore";
import { renderWithProviders } from "@/test/render";

import { TransferFlow } from "./transfer-flow";

type Answer = { status: number; body: unknown };

// Answers by "METHOD url"; a function answers each call anew.
function mockBackend(answers: Record<string, Answer | (() => Answer)>) {
  const fetchMock = vi.fn(async (url: string, init: RequestInit = {}) => {
    const entry = answers[`${init.method ?? "GET"} ${url}`];
    const answer = typeof entry === "function" ? entry() : (entry ?? { status: 404, body: {} });
    return new Response(JSON.stringify(answer.body), { status: answer.status });
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

const SOURCE = {
  name: "Acme Status",
  url: "https://old.example.com",
  version: "v0.2.0",
  schema_version: 26,
  instance_id: "0000",
  database_bytes: 2_500_000,
};

function render() {
  const onDone = vi.fn();
  const onBack = vi.fn();
  const view = renderWithProviders(<TransferFlow token="setup-token" lost={() => false} onBack={onBack} onDone={onDone} />);
  return { ...view, onDone, onBack };
}

const POLL = { timeout: 3000 };

afterEach(() => vi.unstubAllGlobals());

describe("TransferFlow", () => {
  it("connects with a code, shows the old server and transfers", async () => {
    let status: RestoreStatus = { state: "none" };
    const fetchMock = mockBackend({
      "GET /api/setup/import/status": () => ({ status: 200, body: status }),
      "POST /api/setup/transfer/connect": () => ({ status: 200, body: { state: "connected", source: SOURCE } }),
      "POST /api/setup/transfer/start": () => {
        status = { state: "done", source: SOURCE };
        return { status: 202, body: { state: "receiving", source: SOURCE, received: 1_200_000 } };
      },
    });
    const { user, onDone } = render();

    await user.type(await screen.findByLabelText("Transfer code"), "ST1.abc");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    const connect = fetchMock.mock.calls.find(([url]) => url === "/api/setup/transfer/connect") as unknown as [string, RequestInit];
    expect(JSON.parse(connect[1].body as string)).toEqual({ code: "ST1.abc", new_url: window.location.origin });
    expect((connect[1].headers as Record<string, string>)["X-Setup-Token"]).toBe("setup-token");

    expect(await screen.findByText("Acme Status")).toBeInTheDocument();
    expect(screen.getByText("https://old.example.com")).toBeInTheDocument();
    expect(screen.getByText("2.5 MB")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Start transfer" }));
    expect(await screen.findByText("Receiving from the old server… 1.2 MB")).toBeInTheDocument();
    expect(await screen.findByText(/The old server now shows that it moved here/, {}, POLL)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Go to sign in" }));
    expect(onDone).toHaveBeenCalled();
  });

  it("explains a refused code", async () => {
    mockBackend({
      "GET /api/setup/import/status": { status: 200, body: { state: "none" } },
      "POST /api/setup/transfer/connect": { status: 422, body: { error: "used", code: "code_used" } },
    });
    const { user } = render();
    await user.type(await screen.findByLabelText("Transfer code"), "ST1.abc");
    await user.click(screen.getByRole("button", { name: "Connect" }));
    expect(await screen.findByText("This code was already used. Create a new one on the old server.")).toBeInTheDocument();
  });

  it("asks for a code before connecting", async () => {
    const fetchMock = mockBackend({ "GET /api/setup/import/status": { status: 200, body: { state: "none" } } });
    const { user } = render();
    await user.click(await screen.findByRole("button", { name: "Connect" }));
    expect(screen.getByText("Paste the transfer code.")).toBeInTheDocument();
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("offers a retry with a new code after a broken transfer", async () => {
    let status: RestoreStatus = {
      state: "failed",
      source: SOURCE,
      code: "transfer_broken",
      error: "The connection to the old server broke during the transfer: unexpected EOF",
    };
    mockBackend({
      "GET /api/setup/import/status": () => ({ status: 200, body: status }),
      "DELETE /api/setup/import": () => {
        status = { state: "none" };
        return { status: 200, body: status };
      },
    });
    const { user } = render();
    expect(await screen.findByText("The connection broke during the transfer. This database is empty again.")).toBeInTheDocument();
    expect(screen.getByText(/unexpected EOF/)).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again with a new code" }));
    expect(await screen.findByLabelText("Transfer code")).toBeInTheDocument();
  });

  it("warns when the old server didn't hear of the success", async () => {
    mockBackend({
      "GET /api/setup/import/status": { status: 200, body: { state: "done", source: SOURCE, report_failed: true } },
    });
    render();
    expect(await screen.findByRole("alert")).toHaveTextContent("The old server didn't hear that the transfer worked.");
  });
});
