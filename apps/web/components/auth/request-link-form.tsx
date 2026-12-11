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
import { errorCode } from "@/lib/api";
import { emailOnlySchema, getOptions, requestLoginLink, requestPasswordReset, type EmailOnly } from "@/lib/auth";

export type LinkKind = "login" | "reset";

type State = "loading" | "off" | "form" | "sent";

const REQUEST: Record<LinkKind, (input: EmailOnly) => Promise<void>> = {
  login: requestLoginLink,
  reset: requestPasswordReset,
};

// Asks for a sign-in link or a password reset link by email. Shown only
// while email is set up (options.email_links). `notice` explains why the
// form is shown instead of a link that didn't work.
export function RequestLinkForm({ kind, notice }: { kind: LinkKind; notice?: string }) {
  const t = useTranslations("LinkRequest");
  const [state, setState] = useState<State>("loading");
  const [sentTo, setSentTo] = useState("");
  const form = useForm<EmailOnly>({ resolver: zodResolver(emailOnlySchema), defaultValues: { email: "" } });

  useEffect(() => {
    getOptions()
      .then((options) => setState(options.email_links ? "form" : "off"))
      .catch(() => setState("off"));
  }, []);

  async function submit(values: EmailOnly) {
    try {
      await REQUEST[kind](values);
      setSentTo(values.email);
      setState("sent");
    } catch (err) {
      if (errorCode(err) === "email_links_off") setState("off");
      else if (!applyFieldErrors(err, form.setError, ["email"])) toast.error(t("failed"));
    }
  }

  const signInLink = (chunks: React.ReactNode) => (
    <Link href="/" className="text-foreground underline underline-offset-4">
      {chunks}
    </Link>
  );
  const back = <p className="text-center text-sm text-muted-foreground">{t.rich("back", { link: signInLink })}</p>;

  if (state === "loading") return null;

  if (state === "off") {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-lg">{t(`${kind}.title`)}</CardTitle>
          <CardDescription>{t("off")}</CardDescription>
        </CardHeader>
        <CardContent>{back}</CardContent>
      </Card>
    );
  }

  if (state === "sent") {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-lg">{t("sentTitle")}</CardTitle>
          <CardDescription>{t("sent", { email: sentTo })}</CardDescription>
        </CardHeader>
        <CardContent>{back}</CardContent>
      </Card>
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg">{t(`${kind}.title`)}</CardTitle>
        <CardDescription>{t(`${kind}.description`)}</CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={form.handleSubmit(submit)} noValidate>
          <FieldGroup>
            {notice && <FieldError>{notice}</FieldError>}
            <TextField control={form.control} name="email" type="email" label={t("email")} autoComplete="email" />
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t(`${kind}.submit`)}
            </Button>
            {back}
          </FieldGroup>
        </form>
      </CardContent>
    </Card>
  );
}
