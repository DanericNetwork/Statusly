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
import { createDisplay, newDisplaySchema, slugify, TEMPLATES, type Display } from "@/lib/displays";

import { TemplateField } from "./choice-field";

type Values = z.input<typeof newDisplaySchema>;

// Asks for what a new display needs to exist: a name, an address and a
// template. The slug follows the name until it is edited by hand. The rest
// has defaults and is set in the editor.
export function NewDisplayDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (display: Display) => void;
}) {
  const t = useTranslations("Displays");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("newTitle")}</DialogTitle>
          <DialogDescription>{t("newDescription")}</DialogDescription>
        </DialogHeader>
        {/* The dialog unmounts its content when closed, so every opening starts empty. */}
        <NewDisplayForm onCreated={onCreated} />
      </DialogContent>
    </Dialog>
  );
}

function NewDisplayForm({ onCreated }: { onCreated: (display: Display) => void }) {
  const t = useTranslations("Displays");
  const form = useForm<Values>({
    resolver: zodResolver(newDisplaySchema),
    defaultValues: { name: "", slug: "", template: TEMPLATES[0] },
  });
  // Whether the slug was typed rather than made from the name.
  const slugEdited = useRef(false);

  async function submit(values: Values) {
    try {
      const display = await createDisplay({
        name: values.name.trim(),
        slug: values.slug.trim().toLowerCase(),
        template: values.template,
      });
      toast.success(t("createdToast", { name: display.name }));
      onCreated(display);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, ["name", "slug", "template"])) toast.error(t("failed"));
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
          <TemplateField legend={t("template")} />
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
