import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { RestoreStatus } from "@/lib/restore";
import { renderWithProviders } from "@/test/render";

import { RestoreFlow } from "./restore-flow";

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

// FakeXHR stands in for the upload: it reports half the file, then answers.
function mockUpload(answer: Answer) {
  const sent: { headers: Record<string, string>; body: unknown }[] = [];
  class FakeXHR {
    status = 0;
    responseText = "";
    upload: { onprogress: ((e: ProgressEvent) => void) | null } = { onprogress: null };
    onload: (() => void) | null = null;
    onerror: (() => void) | null = null;
    headers: Record<string, string> = {};
    open() {}
    setRequestHeader(name: string, value: string) {
      this.headers[name] = value;
    }
    send(body: unknown) {
      sent.push({ headers: this.headers, body });
      setTimeout(() => {
        this.upload.onprogress?.({ lengthComputable: true, loaded: 50, total: 100 } as ProgressEvent);
        this.status = answer.status;
        this.responseText = JSON.stringify(answer.body);
        this.onload?.();
      }, 0);
    }
  }
  vi.stubGlobal("XMLHttpRequest", FakeXHR);
  return sent;
}

const SUMMARY = {
  source_url: "https://old.example.com",
  created_at: "2026-12-12T10:30:00Z",
  app_version: "v0.2.0",
  schema_version: 24,
  history: true,
  final: true,
  size: 1_400_000,
  tables: 30,
  rows: 1234,
};

function render(props: Partial<React.ComponentProps<typeof RestoreFlow>> = {}) {
  const onDone = vi.fn();
  const onBack = vi.fn();
  const view = renderWithProviders(
    <RestoreFlow token="setup-token" lost={() => false} onBack={onBack} onDone={onDone} {...props} />,
  );
  return { ...view, onDone, onBack };
}

const POLL = { timeout: 3000 };

afterEach(() => vi.unstubAllGlobals());

describe("RestoreFlow", () => {
  it("uploads, checks and restores an export", async () => {
    let status: RestoreStatus = { state: "none" };
    const fetchMock = mockBackend({
      "GET /api/setup/import/status": () => ({ status: 200, body: status }),
      "POST /api/setup/import/check": () => {
        status = { state: "checked", size: SUMMARY.size, summary: SUMMARY };
        return { status: 202, body: { state: "checking" } };
      },
      "POST /api/setup/import/start": () => {
        status = { state: "done", summary: SUMMARY };
        return { status: 202, body: { state: "restoring", progress: { step: "copy", tables_done: 3, tables: 30 } } };
      },
    });
    const sent = mockUpload({ status: 200, body: { state: "uploaded", size: SUMMARY.size } });
    const { user, onDone } = render();

    const file = new File(["data"], "old.statusly");
    await user.upload(await screen.findByLabelText("Export file"), file);
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(sent[0].body).toBe(file);
    expect(sent[0].headers["X-Setup-Token"]).toBe("setup-token");

    await user.type(await screen.findByLabelText("Passphrase"), "correct horse battery staple");
    await user.click(screen.getByRole("button", { name: "Check file" }));
    const check = fetchMock.mock.calls.find(([url]) => url === "/api/setup/import/check") as unknown as [string, RequestInit];
    expect(JSON.parse(check[1].body as string)).toEqual({ passphrase: "correct horse battery staple" });

    expect(await screen.findByText("https://old.example.com", {}, POLL)).toBeInTheDocument();
    expect(screen.getByText("1.4 MB")).toBeInTheDocument();
    expect(screen.getByText("v0.2.0")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Restore" }));
    expect(await screen.findByText("Loading tables… 3 of 30")).toBeInTheDocument();
    await user.click(await screen.findByRole("button", { name: "Go to sign in" }, POLL));
    expect(onDone).toHaveBeenCalled();
  });

  it("asks again after a wrong passphrase", async () => {
    mockBackend({
      "GET /api/setup/import/status": { status: 200, body: { state: "failed", code: "passphrase_wrong", error: "wrong" } },
    });
    render();
    expect(await screen.findByText("This passphrase doesn't open the file.")).toBeInTheDocument();
    expect(screen.getByLabelText("Passphrase")).toBeInTheDocument();
  });

  it("names the version to update to for a newer export", async () => {
    let status: RestoreStatus = { state: "failed", code: "export_too_new", version: "v9.9.0", error: "too new" };
    mockBackend({
      "GET /api/setup/import/status": () => ({ status: 200, body: status }),
      "DELETE /api/setup/import": () => {
        status = { state: "none" };
        return { status: 200, body: status };
      },
    });
    const { user } = render();
    expect(
      await screen.findByText("This export comes from a newer Statusly (v9.9.0). Update this server to v9.9.0 first."),
    ).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Choose another file" }));
    expect(await screen.findByLabelText("Export file")).toBeInTheDocument();
  });

  it("offers a retry after a failed restore", async () => {
    let started = false;
    mockBackend({
      "GET /api/setup/import/status": {
        status: 200,
        body: { state: "failed", code: "restore_failed", error: "load monitors: boom", summary: SUMMARY },
      },
      "POST /api/setup/import/start": () => {
        started = true;
        return { status: 202, body: { state: "restoring", progress: { step: "prepare", tables_done: 0, tables: 30 } } };
      },
    });
    const { user } = render();
    expect(await screen.findByText("The restore failed. The database is empty again, so you can try again.")).toBeInTheDocument();
    expect(screen.getByText("load monitors: boom")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Try again" }));
    await waitFor(() => expect(started).toBe(true));
  });

  it("says when the server already has data", async () => {
    mockBackend({ "GET /api/setup/import/status": { status: 200, body: { state: "none" } } });
    mockUpload({ status: 409, body: { error: "has data", code: "not_empty" } });
    const { user } = render();
    await user.upload(await screen.findByLabelText("Export file"), new File(["x"], "old.statusly"));
    await user.click(screen.getByRole("button", { name: "Upload" }));
    expect(
      await screen.findByText("This server already has data, such as an admin account. A restore only runs on a fresh install."),
    ).toBeInTheDocument();
  });

  it("asks for a file before uploading", async () => {
    mockBackend({ "GET /api/setup/import/status": { status: 200, body: { state: "none" } } });
    const { user } = render();
    await user.click(await screen.findByRole("button", { name: "Upload" }));
    expect(screen.getByText("Choose the export file.")).toBeInTheDocument();
  });
});
