"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { useTranslations } from "next-intl";
import { useForm } from "react-hook-form";
import { toast } from "sonner";

import { useSession } from "@/components/app-shell/session-context";
import { applyFieldErrors, TextField } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { FieldGroup } from "@/components/ui/field";
import { errorCode } from "@/lib/api";
import { changePassword, passwordChangeSchema, type PasswordChange } from "@/lib/auth";

import { PushDevices } from "./push-devices";

const EMPTY: PasswordChange = { current_password: "", password: "", password_confirm: "" };

export function Account() {
  const t = useTranslations("Account");
  const { user, setUser } = useSession();
  const form = useForm<PasswordChange>({ resolver: zodResolver(passwordChangeSchema), defaultValues: EMPTY });

  async function submit(values: PasswordChange) {
    try {
      setUser(await changePassword(values));
      form.reset(EMPTY);
      toast.success(t("passwordChanged"));
    } catch (err) {
      if (errorCode(err) === "wrong_password") {
        form.setError("current_password", { message: "wrongPassword" }, { shouldFocus: true });
      } else if (!applyFieldErrors(err, form.setError, ["current_password", "password"])) {
        toast.error(t("passwordFailed"));
      }
    }
  }

  return (
    <div className="flex max-w-xl flex-col gap-6">
      <Card>
        <CardHeader>
          <CardTitle>{t("profile")}</CardTitle>
        </CardHeader>
        <CardContent>
          <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-sm">
            <dt className="text-muted-foreground">{t("email")}</dt>
            <dd className="truncate">{user.email}</dd>
            <dt className="text-muted-foreground">{t("role")}</dt>
            <dd>{t(`roles.${user.role}`)}</dd>
          </dl>
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <CardTitle>{t("passwordTitle")}</CardTitle>
          <CardDescription>{t("passwordDescription")}</CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={form.handleSubmit(submit)} noValidate>
            {/* Lets password managers file the new password under this account. */}
            <input type="email" name="username" value={user.email} autoComplete="username" readOnly hidden />
            <FieldGroup>
              <TextField
                control={form.control}
                name="current_password"
                type="password"
                label={t("currentPassword")}
                autoComplete="current-password"
              />
              <TextField
                control={form.control}
                name="password"
                type="password"
                label={t("newPassword")}
                autoComplete="new-password"
              />
              <TextField
                control={form.control}
                name="password_confirm"
                type="password"
                label={t("confirmPassword")}
                autoComplete="new-password"
              />
              <Button type="submit" className="self-start" disabled={form.formState.isSubmitting}>
                {t("changePassword")}
              </Button>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
      <PushDevices />
    </div>
  );
}
