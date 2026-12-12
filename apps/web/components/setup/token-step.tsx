"use client";

import { CheckCircle2Icon, XCircleIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useId, useState } from "react";

import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import type { Checks } from "@/lib/setup";

type TokenFormProps = {
  tokenFromEnv: boolean;
  // Checks the token. Resolves with an error message when it's not taken.
  onSubmit: (token: string) => Promise<string | undefined>;
  // Shown before anything is typed, such as after a stored token stopped working.
  error?: string;
};

// Asks for the setup token the backend logs on start.
export function TokenForm({ tokenFromEnv, onSubmit, error: startError }: TokenFormProps) {
  const t = useTranslations("Setup.token");
  const id = useId();
  const [token, setToken] = useState("");
  const [error, setError] = useState(startError);
  const [busy, setBusy] = useState(false);

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    const value = token.trim();
    if (!value) {
      setError(t("required"));
      return;
    }
    setBusy(true);
    setError(await onSubmit(value));
    setBusy(false);
  }

  const command = (chunks: React.ReactNode) => <code className="border bg-field px-1 py-0.5 font-mono text-xs text-foreground">{chunks}</code>;

  return (
    <form onSubmit={submit} noValidate>
      <FieldGroup>
        <Field data-invalid={error ? true : undefined}>
          <FieldLabel htmlFor={id}>{t("label")}</FieldLabel>
          <Input
            id={id}
            type="password"
            autoComplete="off"
            spellCheck={false}
            value={token}
            onChange={(e) => setToken(e.target.value)}
            aria-invalid={error ? true : undefined}
            aria-describedby={`${id}-hint${error ? ` ${id}-error` : ""}`}
          />
          <FieldDescription id={`${id}-hint`}>
            {tokenFromEnv ? t.rich("hintEnv", { code: command }) : t.rich("hint", { code: command })}
          </FieldDescription>
          {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
        </Field>
        <Button type="submit" className="self-start" disabled={busy}>
          {t("submit")}
        </Button>
      </FieldGroup>
    </form>
  );
}

type TokenChecksProps = {
  checks: Checks;
  onContinue: () => void;
  // Starts a restore from an export instead of the normal setup.
  onRestore: () => void;
  // Starts a direct transfer from another server instead.
  onTransfer: () => void;
};

// What the token step checked: the version, the database and its
// migrations. From here the admin sets up from scratch or restores an
// export of another server.
export function TokenChecks({ checks, onContinue, onRestore, onTransfer }: TokenChecksProps) {
  const t = useTranslations("Setup.token");
  const ok = checks.database && checks.migrations;

  return (
    <div className="flex flex-col gap-4">
      <ul className="flex flex-col divide-y border bg-field/40 text-sm">
        <li className="flex items-center justify-between gap-4 px-3 py-2.5">
          <span>{t("version")}</span>
          <span className="font-mono text-muted-foreground">{checks.version || "?"}</span>
        </li>
        <CheckRow label={t("database")} ok={checks.database} />
        <CheckRow label={t("migrations")} ok={checks.migrations} />
      </ul>
      {!ok && <p className="text-sm text-destructive">{t("checksFailed")}</p>}
      <div className="flex flex-wrap gap-2">
        <Button disabled={!ok} onClick={onContinue}>
          {t("continue")}
        </Button>
        <Button variant="outline" disabled={!ok} onClick={onTransfer}>
          {t("transfer")}
        </Button>
        <Button variant="outline" disabled={!ok} onClick={onRestore}>
          {t("restore")}
        </Button>
      </div>
      <p className="text-sm text-muted-foreground">{t("restoreHint")}</p>
    </div>
  );
}

function CheckRow({ label, ok }: { label: string; ok: boolean }) {
  const t = useTranslations("Setup.token");
  return (
    <li className="flex items-center justify-between gap-4 px-3 py-2.5">
      <span>{label}</span>
      <span className="flex items-center gap-1.5">
        {ok ? (
          <CheckCircle2Icon className="size-4 text-success" aria-hidden />
        ) : (
          <XCircleIcon className="size-4 text-destructive" aria-hidden />
        )}
        {ok ? t("ok") : t("notOk")}
      </span>
    </li>
  );
}
