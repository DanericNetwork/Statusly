"use client";

import { LockIcon } from "lucide-react";
import { useRouter } from "next/navigation";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";

import { LanguageSwitcher } from "@/components/language-switcher";
import { StatusPageFrame } from "@/components/public-status/status-page-view";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { ApiError } from "@/lib/api";
import { unlockStatusPage, type LockedStatusPage } from "@/lib/public-status";

import { EditLink } from "./edit-link";

// What a visitor sees of a password-protected page they haven't unlocked:
// its title and logo in its own theme and accent colour, and a password
// form. A right password sets the backend's access cookie, and the server
// then renders the page itself. linkFailed is a share link whose password
// didn't work (proxy.ts sends it here with ?unlock=failed).
export function LockScreen({ slug, page, linkFailed }: { slug: string; page: LockedStatusPage; linkFailed: boolean }) {
  const t = useTranslations("StatusLock");
  const router = useRouter();
  const id = useId();
  const [password, setPassword] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  // The share link's alert stays until the visitor tries a password.
  const [showLinkFailed, setShowLinkFailed] = useState(linkFailed);

  async function unlock(e: React.FormEvent) {
    e.preventDefault();
    if (password === "") {
      setError(t("required"));
      return;
    }
    setBusy(true);
    setError(null);
    setShowLinkFailed(false);
    try {
      await unlockStatusPage(slug, password);
      router.refresh();
    } catch (err) {
      if (err instanceof ApiError && err.status === 422) setError(t("wrong"));
      else if (err instanceof ApiError && err.status === 429) setError(t("tooMany"));
      else setError(t("failed"));
    } finally {
      setBusy(false);
    }
  }

  return (
    <main className="flex flex-1 flex-col">
      <StatusPageFrame
        page={{ ...page, description: "", header_html: "", footer_html: "", style: "", custom_css_url: null }}
        className="sl-lock-page flex-1"
        toolbar={
          <>
            <EditLink slug={slug} />
            <LanguageSwitcher />
          </>
        }
      >
        <form onSubmit={(e) => void unlock(e)} noValidate className="sl-lock mx-auto flex w-full max-w-sm flex-col gap-4 rounded-lg border bg-card p-6 shadow-node">
          <div className="flex flex-col items-center gap-2 text-center">
            <LockIcon className="sl-lock-icon size-5 text-muted-foreground" aria-hidden />
            <h2 className="sl-lock-title font-heading text-lg font-medium">{t("title")}</h2>
            <p className="text-sm text-muted-foreground">{t("description")}</p>
          </div>
          {showLinkFailed && (
            <Alert variant="destructive">
              <AlertDescription>{t("linkFailed")}</AlertDescription>
            </Alert>
          )}
          <Field data-invalid={error !== null || undefined}>
            <FieldLabel htmlFor={id}>{t("password")}</FieldLabel>
            <Input
              id={id}
              type="password"
              autoComplete="current-password"
              autoFocus
              value={password}
              aria-invalid={error !== null || undefined}
              onChange={(e) => setPassword(e.target.value)}
            />
            {error && <FieldError>{error}</FieldError>}
          </Field>
          <Button type="submit" disabled={busy} className="sl-lock-submit">
            {t("open")}
          </Button>
        </form>
      </StatusPageFrame>
    </main>
  );
}
