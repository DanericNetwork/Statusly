"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, TextField } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { FieldError, FieldGroup } from "@/components/ui/field";
import { ApiError, errorCode } from "@/lib/api";
import { getOptions, retryAfterMinutes, signIn, signInSchema, type SignIn, type User } from "@/lib/auth";

export function SignInForm({ onSignedIn }: { onSignedIn: (user: User) => void }) {
  const t = useTranslations("SignIn");
  const [options, setOptions] = useState({ signupOpen: false, emailLinks: false });
  const form = useForm<SignIn>({
    resolver: zodResolver(signInSchema),
    defaultValues: { email: "", password: "" },
  });

  useEffect(() => {
    getOptions()
      .then((o) => setOptions({ signupOpen: o.signup_open, emailLinks: o.email_links }))
      .catch(() => setOptions({ signupOpen: false, emailLinks: false }));
  }, []);

  async function submit(values: SignIn) {
    try {
      onSignedIn(await signIn(values));
    } catch (err) {
      const code = errorCode(err);
      if (code === "invalid_credentials") {
        form.setError("root", { message: t("invalidCredentials") });
        form.resetField("password", { keepError: false });
        form.setFocus("password");
      } else if (code === "too_many_attempts" && err instanceof ApiError) {
        form.setError("root", { message: t("tooManyAttempts", { minutes: retryAfterMinutes(err) }) });
      } else if (!applyFieldErrors(err, form.setError, ["email", "password"])) {
        toast.error(t("failed"));
      }
    }
  }

  const rootError = form.formState.errors.root?.message;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg">{t("title")}</CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={form.handleSubmit(submit)} noValidate>
          <FieldGroup>
            <TextField control={form.control} name="email" type="email" label={t("email")} autoComplete="email" />
            <div className="flex flex-col gap-2">
              <TextField
                control={form.control}
                name="password"
                type="password"
                label={t("password")}
                autoComplete="current-password"
              />
              {options.emailLinks && (
                <Link
                  href="/reset-password"
                  className="self-end text-sm text-muted-foreground underline-offset-4 hover:text-foreground hover:underline"
                >
                  {t("forgotPassword")}
                </Link>
              )}
            </div>
            {rootError && <FieldError>{rootError}</FieldError>}
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {form.formState.isSubmitting ? t("submitting") : t("submit")}
            </Button>
            {options.emailLinks && (
              <Button variant="outline" asChild>
                <Link href="/login/link">{t("emailLink")}</Link>
              </Button>
            )}
            {options.signupOpen && (
              <p className="text-center text-sm text-muted-foreground">
                {t.rich("noAccount", {
                  link: (chunks) => (
                    <Link href="/signup" className="text-foreground underline underline-offset-4">
                      {chunks}
                    </Link>
                  ),
                })}
              </p>
            )}
          </FieldGroup>
        </form>
      </CardContent>
    </Card>
  );
}
