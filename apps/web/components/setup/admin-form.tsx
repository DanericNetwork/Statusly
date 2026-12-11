"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, TextField } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { FieldDescription, FieldGroup } from "@/components/ui/field";
import { MIN_PASSWORD_LENGTH } from "@/lib/auth";
import { adminSchema, type AdminValues } from "@/lib/setup";

type AdminFormProps = {
  // Makes the account; a 422 answer's `fields` go on the inputs.
  save: (values: AdminValues) => Promise<unknown>;
  onSaved: () => void;
  // Called with any other failure. Return true when handled.
  onError?: (err: unknown) => boolean;
};

const FIELDS = ["email", "password", "password_confirm"] as const;

// The first admin account: email and the password twice.
export function AdminForm({ save, onSaved, onError }: AdminFormProps) {
  const t = useTranslations("Setup.admin");
  const form = useForm<AdminValues>({
    resolver: zodResolver(adminSchema),
    defaultValues: { email: "", password: "", password_confirm: "" },
  });

  async function submit(values: AdminValues) {
    try {
      await save(values);
      onSaved();
    } catch (err) {
      if (applyFieldErrors(err, form.setError, FIELDS)) return;
      if (!onError?.(err)) toast.error(t("failed"));
    }
  }

  return (
    <form onSubmit={form.handleSubmit(submit)} noValidate>
      <FieldGroup>
        <TextField control={form.control} name="email" type="email" label={t("email")} autoComplete="email" />
        <div className="flex flex-col gap-2">
          <TextField control={form.control} name="password" type="password" label={t("password")} autoComplete="new-password" />
          <FieldDescription>{t("passwordHint", { min: MIN_PASSWORD_LENGTH })}</FieldDescription>
        </div>
        <TextField
          control={form.control}
          name="password_confirm"
          type="password"
          label={t("passwordConfirm")}
          autoComplete="new-password"
        />
        <Button type="submit" className="self-start" disabled={form.formState.isSubmitting}>
          {t("submit")}
        </Button>
      </FieldGroup>
    </form>
  );
}
