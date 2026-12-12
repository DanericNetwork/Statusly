"use client";

import { CheckCircle2Icon, TriangleAlertIcon } from "lucide-react";
import { useLocale, useTranslations } from "next-intl";
import { useEffect, useId, useState } from "react";

import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Textarea } from "@/components/ui/textarea";
import { ApiError, errorCode } from "@/lib/api";
import {
  connectTransfer,
  discardUpload,
  formatBytes,
  isRunning,
  restoreStatus,
  startTransfer,
  type RestoreStatus,
  type TransferSource,
} from "@/lib/restore";

import { Busy, Restoring } from "./restore-flow";

// How often the page asks how the transfer is going.
const POLL_MS = 1000;

// The codes the page has its own text for.
const KNOWN_ERRORS = [
  "code_invalid",
  "code_wrong",
  "code_expired",
  "code_used",
  "transfer_locked",
  "transfer_over",
  "insecure_url",
  "unreachable",
  "transfer_broken",
  "export_too_new",
  "not_empty",
  "restore_running",
  "file_damaged",
] as const;

type ErrorKey = (typeof KNOWN_ERRORS)[number] | "failed";

function errorKey(code?: string): ErrorKey {
  return (KNOWN_ERRORS as readonly string[]).includes(code ?? "") ? (code as ErrorKey) : "failed";
}

type TransferFlowProps = {
  token: string;
  // Handles the answers that end the wizard's access. Returns true if it did.
  lost: (err: unknown) => boolean;
  onBack: () => void;
  onDone: () => void;
};

// The wizard's direct transfer: paste the old server's transfer code, check
// what it is, then pull everything from it. The backend keeps the state,
// so a reload resumes.
export function TransferFlow({ token, lost, onBack, onDone }: TransferFlowProps) {
  const t = useTranslations("Setup.transfer");
  const locale = useLocale();
  const [status, setStatus] = useState<RestoreStatus | null>(null);
  const [error, setError] = useState<{ code?: string; detail?: string; version?: string }>();

  useEffect(() => {
    let cancelled = false;
    restoreStatus(token)
      .then((s) => !cancelled && setStatus(s))
      .catch((err) => !cancelled && !lost(err) && setStatus({ state: "none" }));
    return () => {
      cancelled = true;
    };
  }, [token, lost]);

  // Polls while the backend receives, checks or restores.
  useEffect(() => {
    if (!status || !isRunning(status)) return;
    const timer = setTimeout(async () => {
      try {
        setStatus(await restoreStatus(token));
      } catch (err) {
        if (!lost(err)) setStatus({ ...status });
      }
    }, POLL_MS);
    return () => clearTimeout(timer);
  }, [status, token, lost]);

  async function act(call: () => Promise<RestoreStatus>) {
    setError(undefined);
    try {
      setStatus(await call());
    } catch (err) {
      if (lost(err)) return;
      const data = err instanceof ApiError ? err.body : {};
      setError({
        code: errorCode(err),
        detail: typeof data.error === "string" ? data.error : undefined,
        version: typeof data.version === "string" ? data.version : undefined,
      });
    }
  }

  const again = () => act(() => discardUpload(token));

  if (!status) return null;

  switch (status.state) {
    case "connected":
      return (
        <div className="flex flex-col gap-4">
          {status.source && <SourceSummary source={status.source} />}
          <p className="text-sm text-muted-foreground">{t("confirmHint")}</p>
          {error && <ErrorText error={error} />}
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => act(() => startTransfer(token))}>{t("start")}</Button>
            <Button variant="ghost" onClick={again}>
              {t("another")}
            </Button>
          </div>
        </div>
      );

    case "receiving":
      return (
        <div className="flex flex-col gap-3">
          <Busy label={t("receiving", { size: formatBytes(status.received ?? 0, locale) })} />
          <p className="text-sm text-muted-foreground">{t("runningHint")}</p>
        </div>
      );

    case "checking":
      return <Busy label={t("checking")} />;

    case "restoring":
      return <Restoring status={status} />;

    case "done":
      return (
        <div className="flex flex-col gap-4">
          <p className="flex items-center gap-2 text-sm">
            <CheckCircle2Icon className="size-4 text-success" aria-hidden />
            {t("done")}
          </p>
          {status.report_failed ? (
            <p role="alert" className="flex items-start gap-2 text-sm text-warning">
              <TriangleAlertIcon className="mt-0.5 size-4 shrink-0" aria-hidden />
              {t("reportFailed")}
            </p>
          ) : (
            <p className="text-sm text-muted-foreground">{t("doneHint")}</p>
          )}
          <Button className="self-start" onClick={onDone}>
            {t("signIn")}
          </Button>
        </div>
      );

    case "failed":
      if (status.source) {
        return (
          <div className="flex flex-col gap-4">
            <ErrorText error={{ code: status.code, detail: status.error, version: status.version }} alert />
            <p className="text-sm text-muted-foreground">{t("failedHint")}</p>
            <div className="flex flex-wrap gap-2">
              <Button onClick={again}>{t("retry")}</Button>
              <Button variant="ghost" onClick={onBack}>
                {t("back")}
              </Button>
            </div>
          </div>
        );
      }
  }

  // none, or a file restore that never got further than its upload: a new
  // code replaces it.
  return <CodeForm error={error} onSubmit={(code) => act(() => connectTransfer(token, code, window.location.origin))} onBack={onBack} />;
}

function ErrorText({ error, alert }: { error: { code?: string; detail?: string; version?: string }; alert?: boolean }) {
  const t = useTranslations("Setup.transfer.errors");
  const code = errorKey(error.code);
  const text = code === "export_too_new" ? t("export_too_new", { version: error.version ?? "?" }) : t(code);
  // The backend's own words help with what the page can't explain itself.
  const showDetail = error.detail && (code === "failed" || code === "unreachable" || code === "transfer_broken");
  return (
    <div role={alert ? "alert" : undefined} className="flex flex-col gap-1">
      <p className="text-sm text-destructive">{text}</p>
      {showDetail && <p className="text-xs break-words text-muted-foreground">{error.detail}</p>}
    </div>
  );
}

function CodeForm({
  error,
  onSubmit,
  onBack,
}: {
  error?: { code?: string; detail?: string; version?: string };
  onSubmit: (code: string) => Promise<void>;
  onBack: () => void;
}) {
  const t = useTranslations("Setup.transfer");
  const id = useId();
  const [code, setCode] = useState("");
  const [missing, setMissing] = useState(false);
  const [busy, setBusy] = useState(false);
  const invalid = missing || !!error;

  async function submit(event: React.FormEvent) {
    event.preventDefault();
    if (!code.trim()) {
      setMissing(true);
      return;
    }
    setBusy(true);
    await onSubmit(code.trim());
    setBusy(false);
  }

  return (
    <form onSubmit={submit} noValidate>
      <FieldGroup>
        <Field data-invalid={invalid ? true : undefined}>
          <FieldLabel htmlFor={id}>{t("code")}</FieldLabel>
          <Textarea
            id={id}
            rows={4}
            autoComplete="off"
            spellCheck={false}
            className="font-mono text-xs break-all"
            value={code}
            onChange={(e) => {
              setCode(e.target.value);
              setMissing(false);
            }}
            aria-invalid={invalid ? true : undefined}
            aria-describedby={`${id}-hint${invalid ? ` ${id}-error` : ""}`}
          />
          <FieldDescription id={`${id}-hint`}>{t("codeHint")}</FieldDescription>
          {missing && <FieldError id={`${id}-error`}>{t("codeRequired")}</FieldError>}
          {!missing && error && (
            <div id={`${id}-error`}>
              <ErrorText error={error} />
            </div>
          )}
        </Field>
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={busy}>
            {busy ? t("connecting") : t("connect")}
          </Button>
          <Button type="button" variant="ghost" onClick={onBack}>
            {t("back")}
          </Button>
        </div>
      </FieldGroup>
    </form>
  );
}

function SourceSummary({ source }: { source: TransferSource }) {
  const t = useTranslations("Setup.transfer.summary");
  const locale = useLocale();
  const rows: [string, string][] = [
    [t("name"), source.name || t("unknown")],
    [t("url"), source.url || t("unknown")],
    [t("version"), source.version || t("unknown")],
    [t("size"), formatBytes(source.database_bytes, locale)],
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
