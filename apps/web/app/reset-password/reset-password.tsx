"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { useState } from "react";
import { useForm } from "react-hook-form";
import { toast } from "sonner";

import { RequestLinkForm } from "@/components/auth/request-link-form";
import { useLinkToken } from "@/components/auth/use-link-token";
import { applyFieldErrors, TextField } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { FieldDescription, FieldGroup } from "@/components/ui/field";
import { errorCode } from "@/lib/api";
import { MIN_PASSWORD_LENGTH, passwordResetSchema, resetPassword, type PasswordReset } from "@/lib/auth";

// /reset-password#token=… sets a new password with the link from a reset
// mail. The token is posted only with the new password, so a mail scanner
// that opens the link doesn't use it up. Without a token the page asks for
// a new link.
export function ResetPassword() {
  const t = useTranslations("PasswordReset");
  const router = useRouter();
  const token = useLinkToken();
  const [invalid, setInvalid] = useState(false);
  const form = useForm<PasswordReset>({
    resolver: zodResolver(passwordResetSchema),
    defaultValues: { password: "", password_confirm: "" },
  });

  async function submit(values: PasswordReset) {
    if (!token) return;
    try {
      await resetPassword(token, values.password);
      toast.success(t("done"));
      router.replace("/");
    } catch (err) {
      if (errorCode(err) === "link_invalid") setInvalid(true);
      else if (!applyFieldErrors(err, form.setError, ["password"])) toast.error(t("failed"));
    }
  }

  if (token === null) return null;
  if (token === "" || invalid) return <RequestLinkForm kind="reset" notice={invalid ? t("invalid") : undefined} />;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg">{t("title")}</CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={form.handleSubmit(submit)} noValidate>
          <FieldGroup>
            <div className="flex flex-col gap-2">
              <TextField
                control={form.control}
                name="password"
                type="password"
                label={t("password")}
                autoComplete="new-password"
              />
              <FieldDescription>{t("passwordHint", { min: MIN_PASSWORD_LENGTH })}</FieldDescription>
            </div>
            <TextField
              control={form.control}
              name="password_confirm"
              type="password"
              label={t("confirmPassword")}
              autoComplete="new-password"
            />
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t("submit")}
            </Button>
          </FieldGroup>
        </form>
      </CardContent>
    </Card>
  );
}
