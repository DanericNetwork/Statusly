"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useRef } from "react";
import { FormProvider, useForm, useWatch } from "react-hook-form";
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
import { createStatusPage, newStatusPageSchema, publicPath, slugify, type StatusPage } from "@/lib/status-pages";

type Values = z.input<typeof newStatusPageSchema>;

// Asks for what a new status page needs to exist: a title and an address.
// The slug follows the title until it is edited by hand. The page starts as
// a draft; the rest is set in the editor.
export function NewPageDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (page: StatusPage) => void;
}) {
  const t = useTranslations("StatusPages");

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>{t("newTitle")}</DialogTitle>
          <DialogDescription>{t("newDescription")}</DialogDescription>
        </DialogHeader>
        {/* The dialog unmounts its content when closed, so every opening starts empty. */}
        <NewPageForm onCreated={onCreated} />
      </DialogContent>
    </Dialog>
  );
}

function NewPageForm({ onCreated }: { onCreated: (page: StatusPage) => void }) {
  const t = useTranslations("StatusPages");
  const form = useForm<Values>({ resolver: zodResolver(newStatusPageSchema), defaultValues: { title: "", slug: "" } });
  // Whether the slug was typed rather than made from the title.
  const slugEdited = useRef(false);

  async function submit(values: Values) {
    try {
      const page = await createStatusPage({ title: values.title.trim(), slug: values.slug.trim().toLowerCase() });
      toast.success(t("createdToast", { title: page.title }));
      onCreated(page);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, ["title", "slug"])) toast.error(t("failed"));
    }
  }

  const slug = useWatch({ control: form.control, name: "slug" });

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex flex-col gap-6">
        <FieldGroup
          onChange={(e) => {
            const target = e.target as HTMLInputElement;
            if (target.name === "slug") slugEdited.current = target.value !== "";
            if (target.name === "title" && !slugEdited.current) {
              form.setValue("slug", slugify(target.value), { shouldValidate: form.formState.isSubmitted });
            }
          }}
        >
          <TextInputField name="title" label={t("pageTitle")} placeholder={t("pageTitlePlaceholder")} />
          <TextInputField
            name="slug"
            label={t("slug")}
            description={t("slugDescription", { path: publicPath(slug || "…") })}
            placeholder={t("slugPlaceholder")}
          />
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
