"use client";

import { CheckCircle2Icon, LoaderCircleIcon } from "lucide-react";
import { useFormatter, useLocale, useTranslations } from "next-intl";
import { useEffect, useId, useState } from "react";

import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { ApiError, errorCode } from "@/lib/api";
import {
  checkExport,
  discardUpload,
  formatBytes,
  isRunning,
  restoreShare,
  restoreStatus,
  startRestore,
  uploadExport,
  type RestoreStatus,
  type RestoreSummary,
} from "@/lib/restore";
import { EXTENSION } from "@/lib/transfer";

// How often the page asks how a check or a restore is going.
const POLL_MS = 1000;

type RestoreFlowProps = {
  token: string;
  // Handles the answers that end the wizard's access. Returns true if it did.
  lost: (err: unknown) => boolean;
  onBack: () => void;
  onDone: () => void;
};

// The wizard's restore from an export: upload, passphrase, summary, then
// the restore itself. The backend keeps the state, so a reload resumes.
export function RestoreFlow({ token, lost, onBack, onDone }: RestoreFlowProps) {
  const t = useTranslations("Setup.restore");
  const [status, setStatus] = useState<RestoreStatus | null>(null);
  const [uploading, setUploading] = useState<number | null>(null);
  const [error, setError] = useState<string>();

  useEffect(() => {
    let cancelled = false;
    restoreStatus(token)
      .then((s) => !cancelled && setStatus(s))
      .catch((err) => !cancelled && !lost(err) && setStatus({ state: "none" }));
    return () => {
      cancelled = true;
    };
  }, [token, lost]);

  // Polls while the backend checks or restores.
  useEffect(() => {
    if (!status || !isRunning(status)) return;
    const timer = setTimeout(async () => {
      try {
        setStatus(await restoreStatus(token));
      } catch (err) {
        // A failed poll tries again, unless the wizard's access ended.
        if (!lost(err)) setStatus({ ...status });
      }
    }, POLL_MS);
    return () => clearTimeout(timer);
  }, [status, token, lost]);

  // Runs one call that answers with the new status.
  async function act(call: () => Promise<RestoreStatus>) {
    setError(undefined);
    try {
      setStatus(await call());
    } catch (err) {
      if (!lost(err)) setError(messageFor(err));
    }
  }

  function messageFor(err: unknown): string {
    switch (errorCode(err)) {
      case "not_empty":
        return t("errors.not_empty");
      case "restore_running":
        return t("errors.restore_running");
      case "file_damaged":
        return t("errors.file_damaged");
    }
    if (err instanceof ApiError && err.status === 413) return t("errors.too_big");
    return t("errors.failed");
  }

  async function upload(file: File) {
    setError(undefined);
    setUploading(0);
    try {
      setStatus(await uploadExport(token, file, setUploading));
    } catch (err) {
      if (!lost(err)) setError(messageFor(err));
    } finally {
      setUploading(null);
    }
  }

  const another = () => act(() => discardUpload(token));

  if (!status) return null;

  if (uploading !== null) {
    return <Busy label={t("uploading", { percent: Math.round(uploading * 100) })} share={uploading} />;
  }

  const failed = status.state === "failed" ? status : null;

  switch (status.state) {
    case "none":
      return <FilePicker error={error} onUpload={upload} onBack={onBack} />;

    case "checking":
      return <Busy label={t("checking")} />;

    case "checked":
      return (
        <div className="flex flex-col gap-4">
          {status.summary && <Summary summary={status.summary} />}
          <p className="text-sm text-muted-foreground">{t("confirmHint")}</p>
          {error && <p className="text-sm text-destructive">{error}</p>}
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => act(() => startRestore(token))}>{t("start")}</Button>
            <Button variant="ghost" onClick={another}>
              {t("another")}
            </Button>
          </div>
        </div>
      );

    case "restoring":
      return <Restoring status={status} />;

    case "done":
      return (
        <div className="flex flex-col gap-4">
          <p className="flex items-center gap-2 text-sm">
            <CheckCircle2Icon className="size-4 text-success" aria-hidden />
            {t("done")}
          </p>
          <Button className="self-start" onClick={onDone}>
            {t("signIn")}
          </Button>
        </div>
      );
  }

  // uploaded, or failed
  const code = failed?.code;
  if (status.state === "uploaded" || code === "passphrase_wrong") {
    return (
      <PassphraseForm
        error={code === "passphrase_wrong" ? t("errors.passphrase_wrong") : error}
        onSubmit={(passphrase) => act(() => checkExport(token, passphrase))}
        onAnother={another}
      />
    );
  }
  return (
    <div className="flex flex-col gap-4">
      <div role="alert" className="flex flex-col gap-1">
        <p className="text-sm text-destructive">{failureText(t, failed)}</p>
        {failed?.error && code !== "export_too_new" && code !== "not_empty" && (
          <p className="text-xs break-words text-muted-foreground">{failed.error}</p>
        )}
      </div>
      {error && <p className="text-sm text-destructive">{error}</p>}
      <div className="flex flex-wrap gap-2">
        {failed?.summary && code !== "not_empty" && (
          <Button onClick={() => act(() => startRestore(token))}>{t("retry")}</Button>
        )}
        {code === "not_empty" ? (
          <Button variant="outline" onClick={onBack}>
            {t("back")}
          </Button>
        ) : (
          <Button variant={failed?.summary ? "ghost" : "default"} onClick={another}>
            {t("another")}
          </Button>
        )}
      </div>
    </div>
  );
}

function failureText(t: ReturnType<typeof useTranslations<"Setup.restore">>, failed: RestoreStatus | null): string {
  switch (failed?.code) {
    case "export_too_new":
      return t("errors.export_too_new", { version: failed.version ?? "?" });
    case "file_damaged":
      return t("errors.file_damaged");
    case "not_empty":
      return t("errors.not_empty");
    case "restore_running":
      return t("errors.restore_running");
  }
  return t("errors.restore_failed");
}

export function Busy({ label, share }: { label: string; share?: number }) {
  return (
    <div className="flex flex-col gap-3" aria-live="polite">
      <p className="flex items-center gap-2 text-sm">
        <LoaderCircleIcon className="size-4 animate-spin text-muted-foreground" aria-hidden />
        {label}
      </p>
      {share !== undefined && <Progress value={share * 100} aria-label={label} />}
    </div>
  );
}

function FilePicker({ error, onUpload, onBack }: { error?: string; onUpload: (file: File) => void; onBack: () => void }) {
  const t = useTranslations("Setup.restore");
  const id = useId();
  const [file, setFile] = useState<File | null>(null);
  const [missing, setMissing] = useState(false);
  const shown = missing ? t("fileRequired") : error;

  function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!file) {
      setMissing(true);
      return;
    }
    onUpload(file);
  }

  return (
    <form onSubmit={submit} noValidate>
      <FieldGroup>
        <Field data-invalid={shown ? true : undefined}>
          <FieldLabel htmlFor={id}>{t("file")}</FieldLabel>
          <Input
            id={id}
            type="file"
            accept={EXTENSION}
            onChange={(e) => {
              setFile(e.target.files?.[0] ?? null);
              setMissing(false);
            }}
            aria-invalid={shown ? true : undefined}
            aria-describedby={`${id}-hint${shown ? ` ${id}-error` : ""}`}
          />
          <FieldDescription id={`${id}-hint`}>{t("fileHint")}</FieldDescription>
          {shown && <FieldError id={`${id}-error`}>{shown}</FieldError>}
        </Field>
        <div className="flex flex-wrap gap-2">
          <Button type="submit">{t("upload")}</Button>
          <Button type="button" variant="ghost" onClick={onBack}>
            {t("back")}
          </Button>
        </div>
      </FieldGroup>
    </form>
  );
}

function PassphraseForm({
  error,
  onSubmit,
  onAnother,
}: {
  error?: string;
  onSubmit: (passphrase: string) => Promise<void>;
  onAnother: () => void;
}) {
  const t = useTranslations("Setup.restore");
  const id = useId();
  const [passphrase, setPassphrase] = useState("");
  const [missing, setMissing] = useState(false);
  const [busy, setBusy] = useState(false);
  const shown = missing ? t("passphraseRequired") : error;

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!passphrase) {
      setMissing(true);
      return;
    }
    setBusy(true);
    await onSubmit(passphrase);
    setBusy(false);
  }

  return (
    <form onSubmit={submit} noValidate>
      <FieldGroup>
        <Field data-invalid={shown ? true : undefined}>
          <FieldLabel htmlFor={id}>{t("passphrase")}</FieldLabel>
          <Input
            id={id}
            type="password"
            autoComplete="off"
            value={passphrase}
            onChange={(e) => {
              setPassphrase(e.target.value);
              setMissing(false);
            }}
            aria-invalid={shown ? true : undefined}
            aria-describedby={`${id}-hint${shown ? ` ${id}-error` : ""}`}
          />
          <FieldDescription id={`${id}-hint`}>{t("passphraseHint")}</FieldDescription>
          {shown && <FieldError id={`${id}-error`}>{shown}</FieldError>}
        </Field>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={busy}>
            {t("check")}
          </Button>
          <Button type="button" variant="ghost" onClick={onAnother}>
            {t("another")}
          </Button>
        </div>
      </FieldGroup>
    </form>
  );
}

function Summary({ summary }: { summary: RestoreSummary }) {
  const t = useTranslations("Setup.restore.summary");
  const format = useFormatter();
  const locale = useLocale();
  const rows: [string, string][] = [
    [t("source"), summary.source_url || t("unknown")],
    [t("created"), format.dateTime(new Date(summary.created_at), { dateStyle: "medium", timeStyle: "short" })],
    [t("size"), formatBytes(summary.size, locale)],
    [t("history"), summary.history ? t("yes") : t("no")],
    [t("final"), summary.final ? t("yes") : t("no")],
    [t("version"), summary.app_version || t("unknown")],
  ];
  return (
    <dl className="flex flex-col divide-y border bg-field/40 text-sm">
      {rows.map(([label, value]) => (
        <div key={label} className="flex items-center justify-between gap-4 px-3 py-2.5">
          <dt>{label}</dt>
          <dd className="truncate text-right text-muted-foreground">{value}</dd>
        </div>
      ))}
    </dl>
  );
}

export function Restoring({ status }: { status: RestoreStatus }) {
  const t = useTranslations("Setup.restore");
  const p = status.progress;
  const step = p?.step ?? "prepare";
  const label =
    step === "copy" && p ? t("steps.copy", { done: p.tables_done, total: p.tables }) : t(`steps.${step}`);
  return (
    <div className="flex flex-col gap-3">
      <Busy label={label} share={restoreShare(p)} />
      <p className="text-sm text-muted-foreground">{t("restoringHint")}</p>
    </div>
  );
}
