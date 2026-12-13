import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/lib/api";
import type { SettingInfo } from "@/lib/settings";
import { renderWithProviders } from "@/test/render";

import { SettingsForm } from "./settings-form";
import { optionNames, pickOption } from "@/test/select";

const toastError = vi.fn();
vi.mock("sonner", () => ({ toast: { error: (...args: unknown[]) => toastError(...args) } }));

afterEach(() => toastError.mockClear());

function info(key: string, over: Partial<SettingInfo> = {}): SettingInfo {
  return { key, env: key.toUpperCase(), value: "", default: "", source: "default", locked: false, secret: false, ...over };
}

const SITE = [
  info("site_name", { value: "Statusly", default: "Statusly" }),
  info("public_url"),
  info("default_language", { value: "nl", default: "nl", options: ["nl", "en", "de"] }),
  info("noindex", { value: true, default: false, source: "env", locked: true }),
];

const invalid = (fields: Record<string, string>) =>
  new ApiError("Check the highlighted fields.", 422, { error: "Check the highlighted fields.", fields });

describe("SettingsForm", () => {
  it("shows each setting with its type, and .env settings read-only", async () => {
    const { user } = renderWithProviders(<SettingsForm settings={SITE} save={vi.fn()} />);

    expect(screen.getByLabelText("Site name")).toHaveValue("Statusly");
    const language = screen.getByRole("combobox", { name: "Default language" });
    expect(language).toHaveTextContent("Nederlands");
    expect(await optionNames(user, language)).toContain("Deutsch");
    const noindex = screen.getByRole("switch", { name: /Hide from search engines/ });
    expect(noindex).toBeChecked();
    expect(noindex).toBeDisabled();
    expect(screen.getByText("from .env")).toHaveAttribute("title", "Set by NOINDEX in .env. Change it there.");
  });

  it("shows where values come from when asked", () => {
    const settings = [info("site_name", { value: "Acme", default: "Statusly", source: "db" }), ...SITE.slice(1)];
    const { rerender } = renderWithProviders(<SettingsForm settings={settings} save={vi.fn()} />);
    expect(screen.queryByText("saved")).not.toBeInTheDocument();
    expect(screen.queryByText("default")).not.toBeInTheDocument();

    rerender(<SettingsForm settings={settings} save={vi.fn()} showSource />);
    expect(screen.getByText("saved")).toHaveAttribute("title", "Changed here, in the settings.");
    expect(screen.getAllByText("default")).toHaveLength(2);
    // A .env setting keeps its own badge.
    expect(screen.getByText("from .env")).toBeInTheDocument();
  });

  it("puts the backend's 422 field errors on their inputs", async () => {
    const save = vi.fn().mockRejectedValue(invalid({ public_url: "must be a full http:// or https:// address" }));
    const onSaved = vi.fn();
    const { user } = renderWithProviders(<SettingsForm settings={SITE} save={save} onSaved={onSaved} />);

    await user.type(screen.getByLabelText("Public URL"), "status.acme.test");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByText("must be a full http:// or https:// address")).toBeInTheDocument();
    expect(screen.getByLabelText("Public URL")).toHaveAttribute("aria-invalid", "true");
    expect(screen.getByLabelText("Public URL")).toHaveFocus();
    expect(save).toHaveBeenCalledWith({ public_url: "status.acme.test" });
    expect(onSaved).not.toHaveBeenCalled();
    expect(toastError).not.toHaveBeenCalled();
  });

  it("sends the changed values and the suggestion", async () => {
    const save = vi.fn().mockResolvedValue({});
    const onSaved = vi.fn();
    const { user } = renderWithProviders(
      <SettingsForm settings={SITE} suggestions={{ public_url: "https://status.acme.test" }} save={save} onSaved={onSaved} />,
    );

    await pickOption(user, screen.getByRole("combobox", { name: "Default language" }), "English");
    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(save).toHaveBeenCalledWith({ public_url: "https://status.acme.test", default_language: "en" });
  });

  it("hands other failures to onError, else shows a toast", async () => {
    const err = new ApiError("nope", 500, {});
    const onError = vi.fn().mockReturnValue(false);
    const { user } = renderWithProviders(
      <SettingsForm settings={SITE} suggestions={{ public_url: "https://a.test" }} save={vi.fn().mockRejectedValue(err)} onError={onError} />,
    );

    await user.click(screen.getByRole("button", { name: "Save" }));

    await waitFor(() => expect(toastError).toHaveBeenCalledWith("Saving didn't work. Try again."));
    expect(onError).toHaveBeenCalledWith(err);
  });

  it("saves changes before a test and shows its result", async () => {
    const save = vi.fn().mockResolvedValue({});
    const test = vi.fn().mockResolvedValue({ ok: false, error: "connection refused" });
    const settings = [
      info("smtp_host"),
      info("smtp_tls", { value: "starttls", default: "starttls", options: ["starttls", "tls", "none"] }),
    ];
    const { user } = renderWithProviders(<SettingsForm settings={settings} save={save} tests={["email"]} test={test} />);

    await user.type(screen.getByLabelText("SMTP server"), "mail.acme.test");
    await pickOption(user, screen.getByRole("combobox", { name: "Encryption" }), "TLS (port 465)");
    await user.click(screen.getByRole("button", { name: "Send a test mail to yourself" }));

    expect(await screen.findByRole("status")).toHaveTextContent("It didn't work: connection refused");
    expect(save).toHaveBeenCalledWith({ smtp_host: "mail.acme.test", smtp_tls: "tls" });
    expect(test).toHaveBeenCalledWith("email");
  });

  it.each([
    ["test_not_ready", "Fill in and save this step before testing it."],
    ["admin_required", "Make the admin account first."],
  ])("says when a test can't run yet (%s)", async (code, message) => {
    const test = vi.fn().mockRejectedValue(new ApiError("can't run", 409, { code }));
    const { user } = renderWithProviders(
      <SettingsForm settings={[info("smtp_host", { value: "x", source: "db" })]} save={vi.fn()} tests={["chat"]} test={test} />,
    );

    await user.click(screen.getByRole("button", { name: "Test chat" }));

    expect(await screen.findByRole("status")).toHaveTextContent(message);
  });
});
