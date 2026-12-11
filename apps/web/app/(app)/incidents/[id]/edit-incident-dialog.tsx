"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { FormProvider, useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors } from "@/components/form-field";
import { IncidentFields, useIncidentChoices } from "@/components/incidents/incident-fields";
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
  fromLocalInput,
  incidentSchema,
  updateIncident,
  valuesFrom,
  type IncidentDetail,
  type IncidentInput,
  type IncidentValues,
} from "@/lib/incidents";

const FIELDS = ["title", "impact", "started_at", "monitor_ids", "status_page_ids"] as const;

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  incident: IncidentDetail;
  onSaved: (incident: IncidentDetail) => void;
};

// Edits an incident's details. Its status follows its updates, so it isn't
// here.
export function EditIncidentDialog({ open, onOpenChange, incident, onSaved }: Props) {
  const t = useTranslations("Incident");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="flex max-h-[calc(100dvh-2rem)] flex-col gap-0 p-0 sm:max-w-xl">
        <DialogHeader className="border-b p-5">
          <DialogTitle>{t("editTitle")}</DialogTitle>
          <DialogDescription>{t("editDescription")}</DialogDescription>
        </DialogHeader>
        {/* The dialog unmounts its content when closed, so every opening starts from the incident as stored. */}
        <EditIncidentForm incident={incident} onSaved={onSaved} />
      </DialogContent>
    </Dialog>
  );
}

function EditIncidentForm({ incident, onSaved }: Pick<Props, "incident" | "onSaved">) {
  const t = useTranslations("Incident");
  const choices = useIncidentChoices();
  const form = useForm<IncidentValues>({ resolver: zodResolver(incidentSchema), defaultValues: valuesFrom(incident) });

  // Sends only what changed, so an untouched start keeps its seconds.
  async function submit(values: IncidentValues) {
    const changed = (name: (typeof FIELDS)[number]) => form.getFieldState(name).isDirty;
    const input: IncidentInput = {
      ...(changed("title") && { title: values.title }),
      ...(changed("impact") && { impact: values.impact }),
      ...(changed("started_at") && { started_at: fromLocalInput(values.started_at) }),
      ...(changed("monitor_ids") && { monitor_ids: values.monitor_ids }),
      ...(changed("status_page_ids") && { status_page_ids: values.status_page_ids }),
    };
    if (Object.keys(input).length === 0) {
      onSaved(incident);
      return;
    }
    try {
      const saved = await updateIncident(incident.id, input);
      toast.success(t("savedToast"));
      onSaved(saved);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, FIELDS)) toast.error(t("failed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex min-h-0 flex-1 flex-col">
        <div className="min-h-0 flex-1 overflow-y-auto p-5">
          <IncidentFields choices={choices} />
        </div>
        <DialogFooter className="m-0">
          <DialogClose asChild>
            <Button type="button" variant="outline">
              {t("cancel")}
            </Button>
          </DialogClose>
          <Button type="submit" disabled={form.formState.isSubmitting}>
            {t("save")}
          </Button>
        </DialogFooter>
      </form>
    </FormProvider>
  );
}
