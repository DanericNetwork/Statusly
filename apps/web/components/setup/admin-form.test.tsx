import { screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError } from "@/lib/api";
import { renderWithProviders } from "@/test/render";

import { AdminForm } from "./admin-form";

const toastError = vi.fn();
vi.mock("sonner", () => ({ toast: { error: (...args: unknown[]) => toastError(...args) } }));

afterEach(() => toastError.mockClear());

async function fillIn(user: ReturnType<typeof renderWithProviders>["user"], password: string, confirm: string) {
  await user.type(screen.getByLabelText("Email"), "ann@example.com");
  await user.type(screen.getByLabelText("Password"), password);
  await user.type(screen.getByLabelText("Password again"), confirm);
  await user.click(screen.getByRole("button", { name: "Create admin account" }));
}

describe("AdminForm", () => {
  it("makes the account", async () => {
    const save = vi.fn().mockResolvedValue({});
    const onSaved = vi.fn();
    const { user } = renderWithProviders(<AdminForm save={save} onSaved={onSaved} />);

    await fillIn(user, "correct horse", "correct horse");

    await waitFor(() => expect(onSaved).toHaveBeenCalled());
    expect(save).toHaveBeenCalledWith({ email: "ann@example.com", password: "correct horse", password_confirm: "correct horse" });
  });

  it("checks that the passwords match before sending", async () => {
    const save = vi.fn();
    const { user } = renderWithProviders(<AdminForm save={save} onSaved={vi.fn()} />);

    await fillIn(user, "correct horse", "correct horsf");

    expect(await screen.findByText("The passwords don't match.")).toBeInTheDocument();
    expect(save).not.toHaveBeenCalled();
  });

  it("puts the backend's 422 field errors on their inputs", async () => {
    const err = new ApiError("Check the highlighted fields.", 422, {
      fields: { email: "This email address is not allowed.", password: "This password is too common." },
    });
    const onSaved = vi.fn();
    const { user } = renderWithProviders(<AdminForm save={vi.fn().mockRejectedValue(err)} onSaved={onSaved} />);

    await fillIn(user, "correct horse", "correct horse");

    expect(await screen.findByText("This email address is not allowed.")).toBeInTheDocument();
    expect(screen.getByText("This password is too common.")).toBeInTheDocument();
    expect(screen.getByLabelText("Email")).toHaveFocus();
    expect(onSaved).not.toHaveBeenCalled();
    expect(toastError).not.toHaveBeenCalled();
  });

  it("shows a toast for other failures", async () => {
    const { user } = renderWithProviders(
      <AdminForm save={vi.fn().mockRejectedValue(new ApiError("boom", 500, {}))} onSaved={vi.fn()} />,
    );

    await fillIn(user, "correct horse", "correct horse");

    await waitFor(() => expect(toastError).toHaveBeenCalledWith("Creating the account didn't work. Try again."));
  });
});
