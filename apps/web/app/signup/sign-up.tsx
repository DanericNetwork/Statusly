"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";
import { useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, TextField } from "@/components/form-field";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { FieldDescription, FieldGroup } from "@/components/ui/field";
import { errorCode } from "@/lib/api";
import { getOptions, MIN_PASSWORD_LENGTH, signUp, signUpSchema, type SignUp as SignUpValues } from "@/lib/auth";

type Open = "loading" | "open" | "closed";

// Shown only while sign-up is open (GET /api/auth/options).
export function SignUp() {
  const t = useTranslations("SignUp");
  const router = useRouter();
  const [open, setOpen] = useState<Open>("loading");
  const form = useForm<SignUpValues>({ resolver: zodResolver(signUpSchema), defaultValues: { email: "", password: "" } });

  useEffect(() => {
    getOptions()
      .then((options) => setOpen(options.signup_open ? "open" : "closed"))
      .catch(() => setOpen("closed"));
  }, []);

  async function submit(values: SignUpValues) {
    try {
      await signUp(values);
      router.push("/");
    } catch (err) {
      const code = errorCode(err);
      if (code === "signup_closed") setOpen("closed");
      else if (code === "email_taken") form.setError("email", { message: "emailTaken" }, { shouldFocus: true });
      else if (!applyFieldErrors(err, form.setError, ["email", "password"])) toast.error(t("failed"));
    }
  }

  const signInLink = (chunks: React.ReactNode) => (
    <Link href="/" className="text-foreground underline underline-offset-4">
      {chunks}
    </Link>
  );

  if (open === "loading") return null;

  if (open === "closed") {
    return (
      <Card>
        <CardHeader>
          <CardTitle className="text-lg">{t("closedTitle")}</CardTitle>
          <CardDescription>{t("closed")}</CardDescription>
        </CardHeader>
        <CardContent>
          <p className="text-sm text-muted-foreground">{t.rich("haveAccount", { link: signInLink })}</p>
        </CardContent>
      </Card>
    );
  }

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
                autoComplete="new-password"
              />
              <FieldDescription>{t("passwordHint", { min: MIN_PASSWORD_LENGTH })}</FieldDescription>
            </div>
            <Button type="submit" disabled={form.formState.isSubmitting}>
              {t("submit")}
            </Button>
            <p className="text-center text-sm text-muted-foreground">{t.rich("haveAccount", { link: signInLink })}</p>
          </FieldGroup>
        </form>
      </CardContent>
    </Card>
  );
}
