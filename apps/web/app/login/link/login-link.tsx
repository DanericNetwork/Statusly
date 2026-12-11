"use client";

import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { useState } from "react";
import { toast } from "sonner";

import { RequestLinkForm } from "@/components/auth/request-link-form";
import { useLinkToken } from "@/components/auth/use-link-token";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { errorCode } from "@/lib/api";
import { signInWithLink } from "@/lib/auth";

// /login/link#token=… signs in with the link from a sign-in mail. The token
// is posted only when the user clicks, so a mail scanner that opens the
// link doesn't use it up. Without a token the page asks for a new link.
export function LoginLink() {
  const t = useTranslations("LoginLink");
  const router = useRouter();
  const token = useLinkToken();
  const [invalid, setInvalid] = useState(false);
  const [busy, setBusy] = useState(false);

  async function signIn(token: string) {
    setBusy(true);
    try {
      await signInWithLink(token);
      router.replace("/");
    } catch (err) {
      if (errorCode(err) === "link_invalid") setInvalid(true);
      else toast.error(t("failed"));
      setBusy(false);
    }
  }

  if (token === null) return null;
  if (token === "" || invalid) return <RequestLinkForm kind="login" notice={invalid ? t("invalid") : undefined} />;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-lg">{t("title")}</CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col">
        <Button onClick={() => signIn(token)} disabled={busy}>
          {busy ? t("submitting") : t("submit")}
        </Button>
      </CardContent>
    </Card>
  );
}
