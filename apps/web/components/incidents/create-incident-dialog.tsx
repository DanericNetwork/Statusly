"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { FormProvider, useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogClose,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  createIncident,
  fromLocalInput,
  newIncidentSchema,
  toLocalInput,
  type IncidentDetail,
  type NewIncidentValues,
} from "@/lib/incidents";

import { IncidentFields, useIncidentChoices } from "./incident-fields";

const FIELDS = ["title", "impact", "message", "started_at", "monitor_ids", "status_page_ids"] as const;

// What a new incident starts with, such as the monitor of an outage and
// when the outage started.
export type IncidentPrefill = { monitorIds?: number[]; startedAt?: string };

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  initial?: IncidentPrefill;
  // Called with the new incident. Without it, its page opens.
  onCreated?: (incident: IncidentDetail) => void;
};

// Opens an incident: its details and the first update's message.
export function CreateIncidentDialog({ open, onOpenChange, initial, onCreated }: Props) {
  const t = useTranslations("Incidents");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 sm:max-w-xl">
        <DialogHeader className="border-b p-5">
          <DialogTitle>{t("createTitle")}</DialogTitle>
          <DialogDescription>{t("createDescription")}</DialogDescription>
        </DialogHeader>
        {/* The dialog unmounts its content when closed, so every opening starts from `initial`. */}
        <CreateIncidentForm initial={initial} onCreated={onCreated} />
      </DialogContent>
    </Dialog>
  );
}

function CreateIncidentForm({ initial, onCreated }: Pick<Props, "initial" | "onCreated">) {
  const t = useTranslations("Incidents");
  const router = useRouter();
  const choices = useIncidentChoices();
  const form = useForm<NewIncidentValues>({
    resolver: zodResolver(newIncidentSchema),
    defaultValues: {
      title: "",
      impact: "minor",
      message: "",
      started_at: initial?.startedAt ? toLocalInput(initial.startedAt) : "",
      monitor_ids: initial?.monitorIds ?? [],
      status_page_ids: [],
    },
  });

  async function submit(values: NewIncidentValues) {
    try {
      const incident = await createIncident({
        title: values.title,
        impact: values.impact,
        message: values.message,
        // A prefilled start that wasn't changed keeps its seconds.
        ...(values.started_at && {
          started_at:
            initial?.startedAt && values.started_at === toLocalInput(initial.startedAt)
              ? initial.startedAt
              : fromLocalInput(values.started_at),
        }),
        monitor_ids: values.monitor_ids,
        status_page_ids: values.status_page_ids,
      });
      toast.success(t("createdToast"));
      if (onCreated) onCreated(incident);
      else router.push(`/incidents/${incident.id}`);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, FIELDS)) toast.error(t("failed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex min-h-0 flex-1 flex-col">
        <div className="min-h-0 flex-1 overflow-y-auto p-5">
          <IncidentFields choices={choices} withMessage />
        </div>
        <DialogFooter className="m-0">
          <DialogClose asChild>
            <Button type="button" variant="outline">
              {t("cancel")}
            </Button>
          </DialogClose>
          <Button type="submit" disabled={form.formState.isSubmitting}>
            {t("create")}
          </Button>
        </DialogFooter>
      </form>
    </FormProvider>
  );
}
