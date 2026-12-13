"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useRef } from "react";
import { FormProvider, useForm } from "react-hook-form";
import { toast } from "sonner";
import type { z } from "zod";

import { applyFieldErrors } from "@/components/form-field";
import { TextInputField } from "@/components/monitors/fields";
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
import { slugify } from "@/lib/displays";
import { createRotation, newRotationSchema, type Rotation } from "@/lib/rotations";

type Values = z.input<typeof newRotationSchema>;

// Asks for what a new rotation needs to exist: a name and an address. The
// slug follows the name until it is edited by hand. Its displays and the
// rest are set in the editor.
export function NewRotationDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (rotation: Rotation) => void;
}) {
  const t = useTranslations("Rotations");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("newTitle")}</DialogTitle>
          <DialogDescription>{t("newDescription")}</DialogDescription>
        </DialogHeader>
        {/* The dialog unmounts its content when closed, so every opening starts empty. */}
        <NewRotationForm onCreated={onCreated} />
      </DialogContent>
    </Dialog>
  );
}

function NewRotationForm({ onCreated }: { onCreated: (rotation: Rotation) => void }) {
  const t = useTranslations("Rotations");
  const form = useForm<Values>({ resolver: zodResolver(newRotationSchema), defaultValues: { name: "", slug: "" } });
  // Whether the slug was typed rather than made from the name.
  const slugEdited = useRef(false);

  async function submit(values: Values) {
    try {
      const rotation = await createRotation({ name: values.name.trim(), slug: values.slug.trim().toLowerCase() });
      toast.success(t("createdToast", { name: rotation.name }));
      onCreated(rotation);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, ["name", "slug"])) toast.error(t("failed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex flex-col gap-6">
        <FieldGroup
          onChange={(e) => {
            const target = e.target as HTMLInputElement;
            if (target.name === "slug") slugEdited.current = target.value !== "";
            if (target.name === "name" && !slugEdited.current) {
              form.setValue("slug", slugify(target.value), { shouldValidate: form.formState.isSubmitted });
            }
          }}
        >
          <TextInputField name="name" label={t("name")} placeholder={t("namePlaceholder")} />
          <TextInputField name="slug" label={t("slug")} description={t("slugDescription")} placeholder={t("slugPlaceholder")} />
        </FieldGroup>
        <DialogFooter>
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
