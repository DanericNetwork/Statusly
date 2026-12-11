"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useEffect } from "react";
import { useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, TextField } from "@/components/form-field";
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
import { FieldGroup } from "@/components/ui/field";
import { agentNameSchema, type AgentName } from "@/lib/agents";
import { errorCode } from "@/lib/api";

type Props = {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  // Add or rename: picks the texts.
  mode: "create" | "rename";
  // The name the field starts with each time the dialog opens.
  initialName?: string;
  // Saves the name; throws the backend's refusal, which the form shows.
  onSave: (name: string) => Promise<void>;
};

// Asks for an agent's name, to add the agent or to rename it. A name in use
// shows on the field.
export function AgentNameDialog({ open, onOpenChange, mode, initialName = "", onSave }: Props) {
  const t = useTranslations("Agents");
  const form = useForm<AgentName>({ resolver: zodResolver(agentNameSchema), defaultValues: { name: initialName } });

  useEffect(() => {
    if (open) form.reset({ name: initialName });
  }, [open, initialName, form]);

  async function submit(values: AgentName) {
    try {
      await onSave(values.name);
    } catch (err) {
      if (errorCode(err) === "name_taken") {
        form.setError("name", { message: "agentNameTaken" }, { shouldFocus: true });
      } else if (!applyFieldErrors(err, form.setError, ["name"])) {
        toast.error(t(mode === "create" ? "createFailed" : "failed"));
      }
    }
  }

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t(mode === "create" ? "createTitle" : "renameTitle")}</DialogTitle>
          <DialogDescription>{t(mode === "create" ? "createDescription" : "renameDescription")}</DialogDescription>
        </DialogHeader>
        <form onSubmit={form.handleSubmit(submit)} noValidate className="flex flex-col gap-4">
          <FieldGroup>
            <TextField control={form.control} name="name" label={t("name")} autoComplete="off" />
          </FieldGroup>
          <DialogFooter>
            <DialogClose asChild>
              <Button type="button" variant="outline">
                {t("cancel")}
              </Button>
            </DialogClose>
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t(mode === "create" ? "add" : "save")}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
