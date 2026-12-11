import { screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";

import type { StepView } from "@/lib/setup";
import { renderWithProviders } from "@/test/render";

import { ReviewStep } from "./review-step";

function step(name: string, status: StepView["status"], over: Partial<StepView> = {}): StepView {
  return { name, status, optional: false, skipped: false, ...over };
}

function rowOf(label: string) {
  return screen.getByText(label).closest("li") as HTMLElement;
}

describe("ReviewStep", () => {
  it("shows each step's light, and blocks finishing while a step is red", () => {
    const steps = [
      step("token", "green"),
      step("admin", "green"),
      step("site", "red"),
      step("email", "amber", { optional: true }),
      step("review", "red"),
    ];
    renderWithProviders(<ReviewStep steps={steps} onEdit={vi.fn()} onFinish={vi.fn()} />);

    expect(screen.queryByText("Review")).not.toBeInTheDocument();
    expect(within(rowOf("Admin account")).getByText("Done")).toHaveAttribute("data-status", "green");
    expect(within(rowOf("Site")).getByText("Needs attention")).toHaveAttribute("data-status", "red");
    expect(within(rowOf("Email")).getByText("Not set up")).toHaveAttribute("data-status", "amber");
    expect(screen.getByRole("status")).toHaveTextContent("Finish these steps first: Site.");
    expect(screen.getByRole("button", { name: "Finish setup" })).toBeDisabled();
  });

  it("lets setup finish with optional steps amber or skipped", async () => {
    const steps = [
      step("token", "green"),
      step("admin", "green"),
      step("site", "green"),
      step("email", "amber", { optional: true, skipped: true }),
      step("review", "amber"),
    ];
    const onFinish = vi.fn().mockResolvedValue(undefined);
    const { user } = renderWithProviders(<ReviewStep steps={steps} onEdit={vi.fn()} onFinish={onFinish} />);

    expect(within(rowOf("Email")).getByText("Skipped")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(/optional steps aren't set up/);

    await user.click(screen.getByRole("button", { name: "Finish setup" }));
    await waitFor(() => expect(onFinish).toHaveBeenCalled());
  });

  it("says when everything is green and opens a step to edit", async () => {
    const steps = [step("token", "green"), step("admin", "green"), step("site", "green"), step("review", "green")];
    const onEdit = vi.fn();
    const { user } = renderWithProviders(<ReviewStep steps={steps} onEdit={onEdit} onFinish={vi.fn()} />);

    expect(screen.getByRole("status")).toHaveTextContent("Everything is set up.");
    expect(screen.getByRole("button", { name: "Finish setup" })).toBeEnabled();

    await user.click(screen.getByRole("button", { name: "Edit Site" }));
    expect(onEdit).toHaveBeenCalledWith("site");
  });
});
