"use client";

import { useTranslations } from "next-intl";
import { useState } from "react";

import { Button } from "@/components/ui/button";
import { STEP_REVIEW, type StepView } from "@/lib/setup";

import { StatusDot, useStatusText, useStepLabel } from "./step-status";

type ReviewStepProps = {
  steps: StepView[];
  onEdit: (step: string) => void;
  // Finishes setup. Rejects when the backend refused.
  onFinish: () => Promise<void>;
};

// Every step with its light. Finishing needs every step out of red.
export function ReviewStep({ steps, onEdit, onFinish }: ReviewStepProps) {
  const t = useTranslations("Setup.review");
  const label = useStepLabel();
  const statusText = useStatusText();
  const [busy, setBusy] = useState(false);
  const shown = steps.filter((s) => s.name !== STEP_REVIEW);
  const red = shown.filter((s) => s.status === "red");
  const amber = shown.some((s) => s.status === "amber");

  async function finish() {
    setBusy(true);
    try {
      await onFinish();
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex flex-col gap-5">
      <ul className="divide-y border bg-field/40">
        {shown.map((step) => (
          <li key={step.name} className="flex items-center gap-3 px-3 py-2.5 text-sm">
            <StatusDot status={step.status} />
            <span className="flex-1">{label(step.name)}</span>
            <span className="font-mono text-xs text-muted-foreground uppercase" data-status={step.status}>
              {statusText(step)}
            </span>
            <Button variant="ghost" size="sm" onClick={() => onEdit(step.name)} aria-label={t("edit", { step: label(step.name) })}>
              {t("editShort")}
            </Button>
          </li>
        ))}
      </ul>

      {red.length > 0 ? (
        <p className="text-sm text-destructive" role="status">
          {t("blocked", { steps: red.map((s) => label(s.name)).join(", ") })}
        </p>
      ) : amber ? (
        <p className="text-sm text-muted-foreground" role="status">
          {t("optionalOpen")}
        </p>
      ) : (
        <p className="text-sm text-muted-foreground" role="status">
          {t("ready")}
        </p>
      )}

      <Button className="self-start" disabled={red.length > 0 || busy} onClick={finish}>
        {t("finish")}
      </Button>
    </div>
  );
}
