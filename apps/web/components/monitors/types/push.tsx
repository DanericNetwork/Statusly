"use client";

import { CopyIcon, HeartPulseIcon, RefreshCwIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";
import { toast } from "sonner";
import { z } from "zod";

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { regeneratePushToken, type Monitor } from "@/lib/monitors";

import { NumberField } from "../fields";
import type { MonitorTypeDef } from "./registry";

// Type "push" (internal/check/pushcheck): a heartbeat. A cron job, a backup
// or a service behind a firewall calls the monitor's push URL, and the
// monitor goes down when the calls stop for longer than the interval plus
// the grace. The push URL exists once the monitor is saved.

// Matches the backend's limits in pushcheck.
const DEFAULT_GRACE = 60;
const MAX_GRACE = 24 * 60 * 60;

const configSchema = z.object({
  grace_seconds: z
    .number({ error: "numberRequired" })
    .int("wholeNumber")
    .min(0, "graceRange")
    .max(MAX_GRACE, "graceRange"),
});

type PushConfig = z.infer<typeof configSchema>;

function newConfig(): PushConfig {
  return { grace_seconds: DEFAULT_GRACE };
}

function fromConfig(config: Record<string, unknown>): PushConfig {
  return { grace_seconds: typeof config.grace_seconds === "number" ? config.grace_seconds : DEFAULT_GRACE };
}

function toConfig(v: PushConfig): Record<string, unknown> {
  return { grace_seconds: v.grace_seconds };
}

// The examples a job can copy. curl -f fails on an error answer, -sS stays
// quiet unless something goes wrong, and -m bounds the call.
function examples(url: string) {
  const curl = "curl -fsS -m 10 --retry 3 -o /dev/null";
  return {
    curl: `${curl} "${url}"`,
    down: `${curl} "${url}?status=down&msg=Backup%20failed"`,
    cron: `* * * * * /usr/local/bin/backup.sh && ${curl} "${url}"`,
  };
}

function CopyField({ label, value, multiline = false }: { label: string; value: string; multiline?: boolean }) {
  const t = useTranslations("PushMonitor");
  const id = useId();

  async function copy() {
    try {
      await navigator.clipboard.writeText(value);
      toast.success(t("copied"));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  return (
    <Field>
      <FieldLabel htmlFor={id}>{label}</FieldLabel>
      <div className="flex items-start gap-2">
        {multiline ? (
          <Textarea
            id={id}
            readOnly
            value={value}
            rows={2}
            className="min-h-0 resize-none font-mono text-xs"
            onFocus={(e) => e.currentTarget.select()}
          />
        ) : (
          <Input id={id} readOnly value={value} className="font-mono text-xs" onFocus={(e) => e.currentTarget.select()} />
        )}
        <Button type="button" variant="outline" size="icon" aria-label={t("copyLabel", { what: label })} onClick={() => void copy()}>
          <CopyIcon />
        </Button>
      </div>
    </Field>
  );
}

function PushUrl({ monitor, onMonitorChange }: { monitor: Monitor; onMonitorChange: (monitor: Monitor) => void }) {
  const t = useTranslations("PushMonitor");
  const [confirmOpen, setConfirmOpen] = useState(false);
  const url = monitor.push_url ?? "";
  const ex = examples(url);

  async function regenerate() {
    try {
      const saved = await regeneratePushToken(monitor.id);
      onMonitorChange(saved);
      toast.success(t("regenerated"));
    } catch {
      toast.error(t("regenerateFailed"));
    }
  }

  return (
    <FieldSet>
      <FieldLegend>{t("urlTitle")}</FieldLegend>
      <FieldDescription>{t("urlDescription")}</FieldDescription>
      <FieldGroup>
        <CopyField label={t("url")} value={url} />
        <CopyField label={t("curlExample")} value={ex.curl} multiline />
        <CopyField label={t("downExample")} value={ex.down} multiline />
        <CopyField label={t("cronExample")} value={ex.cron} multiline />
        <Button type="button" variant="outline" className="self-start" onClick={() => setConfirmOpen(true)}>
          <RefreshCwIcon />
          {t("regenerate")}
        </Button>
      </FieldGroup>

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("regenerateTitle")}</AlertDialogTitle>
            <AlertDialogDescription>{t("regenerateDescription")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void regenerate()}>
              {t("regenerateConfirm")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </FieldSet>
  );
}

function PushFields({ monitor, onMonitorChange }: { monitor: Monitor | null; onMonitorChange: (monitor: Monitor) => void }) {
  const t = useTranslations("PushMonitor");
  return (
    <FieldGroup>
      <NumberField name="config.grace_seconds" label={t("grace")} description={t("graceDescription")} min={0} max={MAX_GRACE} />
      {monitor ? (
        <PushUrl monitor={monitor} onMonitorChange={onMonitorChange} />
      ) : (
        <p className="text-sm text-muted-foreground">{t("urlAfterSave")}</p>
      )}
    </FieldGroup>
  );
}

export const push: MonitorTypeDef<PushConfig> = {
  type: "push",
  icon: HeartPulseIcon,
  pushed: true,
  configSchema,
  newConfig,
  fromConfig,
  toConfig,
  configFields: ["grace_seconds"],
  Fields: PushFields,
  // A push monitor has no target; the job calls it.
  target: () => "",
};
