"use client";

import { useTranslations } from "next-intl";

import type { StepStatus, StepView } from "@/lib/setup";

const DOT: Record<StepStatus, string> = {
  green: "bg-emerald-500",
  amber: "bg-amber-500",
  red: "bg-destructive",
};

// A step's light: green done, amber optional and not set up, red needed.
export function StatusDot({ status }: { status: StepStatus }) {
  return <span aria-hidden className={`inline-block size-2.5 shrink-0 rounded-full ${DOT[status]}`} />;
}

// A step's name. Integrations without a translation show their id.
export function useStepLabel() {
  const t = useTranslations("Setup.steps");
  const has = t.has as (key: string) => boolean;
  const translate = t as unknown as (key: string) => string;
  return (name: string) => (has(name) ? translate(name) : name);
}

// What a step's light means, in words.
export function useStatusText() {
  const t = useTranslations("Setup.status");
  return (step: Pick<StepView, "status" | "skipped">) => (step.skipped ? t("skipped") : t(step.status));
}
