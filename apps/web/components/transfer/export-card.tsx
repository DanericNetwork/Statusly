"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useId } from "react";
import { Controller, useForm } from "react-hook-form";
import { toast } from "sonner";

import { MOVE_ALLOWED_ATTR } from "@/components/app-shell/move-banner";
import { useMove } from "@/components/app-shell/session-context";
import { TextField } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldContent, FieldDescription, FieldGroup, FieldLabel } from "@/components/ui/field";
import { exportSchema, MIN_PASSPHRASE_LENGTH, startExport, type ExportInput } from "@/lib/transfer";

const EMPTY: ExportInput = { passphrase: "", passphrase_confirm: "", history: true };

// Downloads the whole instance as one encrypted file, to restore on another
// server.
export function ExportCard() {
  const t = useTranslations("Transfer");
  const historyId = useId();
  const move = useMove();
  const form = useForm<ExportInput>({ resolver: zodResolver(exportSchema), defaultValues: EMPTY });

  async function submit(values: ExportInput) {
    try {
      await startExport(values);
      form.reset(EMPTY);
      toast.success(t("started"));
    } catch {
      toast.error(t("failed"));
    }
  }

  return (
    <Card className="max-w-2xl">
      <CardHeader>
        <CardTitle>{t("exportTitle")}</CardTitle>
        <CardDescription>{t("exportDescription")}</CardDescription>
      </CardHeader>
      <CardContent>
        {/* The final export of a move is taken while everything else is frozen. */}
        <form onSubmit={form.handleSubmit(submit)} noValidate className="flex flex-col gap-6" {...{ [MOVE_ALLOWED_ATTR]: "" }}>
          {move.moving ? (
            <p className="rounded-md border border-warning/40 bg-warning/10 px-3 py-2 text-sm">{t("finalNote")}</p>
          ) : null}
          <FieldGroup>
            <TextField control={form.control} name="passphrase" type="password" label={t("passphrase")} autoComplete="new-password" />
            <TextField
              control={form.control}
              name="passphrase_confirm"
              type="password"
              label={t("passphraseConfirm")}
              autoComplete="new-password"
            />
            <p className="text-sm text-muted-foreground">{t("passphraseHint", { min: MIN_PASSPHRASE_LENGTH })}</p>
            <Controller
              control={form.control}
              name="history"
              render={({ field }) => (
                <Field orientation="horizontal">
                  <Checkbox id={historyId} checked={field.value} onCheckedChange={(on) => field.onChange(on === true)} />
                  <FieldContent>
                    <FieldLabel htmlFor={historyId} className="font-normal">
                      {t("history")}
                    </FieldLabel>
                    <FieldDescription>{t("historyDescription")}</FieldDescription>
                  </FieldContent>
                </Field>
              )}
            />
          </FieldGroup>
          <div>
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t("download")}
            </Button>
          </div>
        </form>
      </CardContent>
    </Card>
  );
}
