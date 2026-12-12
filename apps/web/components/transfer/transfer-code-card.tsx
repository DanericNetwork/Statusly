"use client";

import { CheckCircle2Icon, CopyIcon, LoaderCircleIcon } from "lucide-react";
import { useFormatter, useLocale, useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";

import { useSession } from "@/components/app-shell/session-context";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { errorCode } from "@/lib/api";
import { getMove } from "@/lib/move";
import { formatBytes } from "@/lib/restore";
import {
  createTransferCode,
  discardTransferCode,
  getTransferCode,
  transferRunning,
  type TransferCodeStatus,
} from "@/lib/transfer";

// How often the card asks how the transfer is going.
const POLL_MS = 2000;

// A direct transfer to a new server: a one-time code, which the new
// server's setup wizard takes to pull everything from here.
export function TransferCodeCard() {
  const t = useTranslations("TransferCode");
  const format = useFormatter();
  const locale = useLocale();
  const { setMove } = useSession();
  const [status, setStatus] = useState<TransferCodeStatus | null>(null);
  // The code is shown once, in the answer that made it, while it is ready.
  const [code, setCode] = useState<string>();
  const [busy, setBusy] = useState(false);
  const lastState = useRef<string | undefined>(undefined);

  useEffect(() => {
    let cancelled = false;
    getTransferCode()
      .then((s) => !cancelled && setStatus(s))
      .catch(() => !cancelled && setStatus({ state: "none" }));
    return () => {
      cancelled = true;
    };
  }, []);

  // Polls while a code waits or a transfer runs.
  useEffect(() => {
    if (!status || !transferRunning(status)) return;
    const timer = setTimeout(async () => {
      try {
        setStatus(await getTransferCode());
      } catch {
        setStatus({ ...status });
      }
    }, POLL_MS);
    return () => clearTimeout(timer);
  }, [status]);

  // The transfer starts and ends move mode: show it at once.
  useEffect(() => {
    if (!status) return;
    const previous = lastState.current;
    lastState.current = status.state;
    if (previous === undefined || previous === status.state) return;
    if (status.state !== "ready") getMove().then(setMove, () => undefined);
  }, [status, setMove]);

  async function run(action: () => Promise<TransferCodeStatus>, failed: string) {
    setBusy(true);
    try {
      const s = await action();
      setCode(s.code);
      setStatus(s);
    } catch (err) {
      switch (errorCode(err)) {
        case "no_public_url":
          toast.error(t("noPublicURL"));
          break;
        case "transfer_running":
          toast.error(t("running"));
          setStatus(await getTransferCode().catch(() => status));
          break;
        default:
          toast.error(failed);
      }
    } finally {
      setBusy(false);
    }
  }

  async function copy() {
    if (!code) return;
    try {
      await navigator.clipboard.writeText(code);
      toast.success(t("copied"));
    } catch {
      toast.error(t("copyFailed"));
    }
  }

  const when = (iso?: string) => (iso ? format.dateTime(new Date(iso), { dateStyle: "medium", timeStyle: "short" }) : "");
  const create = (
    <Button variant={status?.state === "done" ? "outline" : "default"} disabled={busy} onClick={() => run(createTransferCode, t("createFailed"))}>
      {status?.state === "none" ? t("create") : t("createNew")}
    </Button>
  );

  return (
    <Card className="max-w-2xl">
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          {t("title")}
          {status && (status.state === "sending" || status.state === "waiting") ? (
            <Badge variant="outline" className="border-warning/30 bg-warning/10 text-warning">
              {t("badgeRunning")}
            </Badge>
          ) : null}
        </CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4 text-sm">
        {!status ? null : status.state === "ready" ? (
          <>
            {code ? (
              <div className="flex flex-col gap-2">
                <pre
                  aria-label={t("codeLabel")}
                  className="border bg-field/40 px-3 py-2.5 font-mono text-xs break-all whitespace-pre-wrap select-all"
                >
                  {code}
                </pre>
                <p className="text-muted-foreground">{t("codeHint", { expires: when(status.expires_at) })}</p>
              </div>
            ) : (
              <p className="text-muted-foreground">{t("codeHidden", { expires: when(status.expires_at) })}</p>
            )}
            <p className="text-muted-foreground">{t("readyBody")}</p>
            <div className="flex flex-wrap gap-2">
              {code ? (
                <Button onClick={copy}>
                  <CopyIcon aria-hidden />
                  {t("copy")}
                </Button>
              ) : (
                create
              )}
              <Button variant="ghost" disabled={busy} onClick={() => run(discardTransferCode, t("discardFailed"))}>
                {t("discard")}
              </Button>
            </div>
          </>
        ) : status.state === "sending" || status.state === "waiting" ? (
          <>
            <p className="flex items-center gap-2" aria-live="polite">
              <LoaderCircleIcon className="size-4 animate-spin text-muted-foreground" aria-hidden />
              {status.state === "sending"
                ? status.sent_bytes !== undefined
                  ? t("sendingBytes", { size: formatBytes(status.sent_bytes, locale) })
                  : t("sending")
                : t("waiting")}
            </p>
            <p className="text-muted-foreground">
              {t("runningBody")} {status.deadline ? t("deadline", { deadline: when(status.deadline) }) : null}
            </p>
            <div>
              <Button variant="outline" disabled={busy} onClick={() => run(discardTransferCode, t("cancelFailed"))}>
                {t("cancel")}
              </Button>
            </div>
          </>
        ) : (
          <>
            {status.state === "done" && status.same_url ? (
              <p className="flex items-center gap-2">
                <CheckCircle2Icon className="size-4 text-success" aria-hidden />
                <span>{t("doneSameUrl")}</span>
              </p>
            ) : status.state === "done" ? (
              <p className="flex items-center gap-2">
                <CheckCircle2Icon className="size-4 text-success" aria-hidden />
                <span>
                  {t.rich("done", {
                    url: status.new_url ?? "",
                    link: (chunks) => (
                      <a href={status.new_url} className="font-medium underline underline-offset-4">
                        {chunks}
                      </a>
                    ),
                  })}
                </span>
              </p>
            ) : null}
            {status.state === "done" ? (
              <p className="text-muted-foreground">{t(status.same_url ? "doneSameUrlBody" : "doneBody")}</p>
            ) : null}
            {status.state === "failed" ? (
              <div role="alert" className="flex flex-col gap-1">
                <p className="text-destructive">{t("failed")}</p>
                {status.error ? <p className="text-xs break-words text-muted-foreground">{status.error}</p> : null}
              </div>
            ) : null}
            {status.state === "expired" ? <p className="text-muted-foreground">{t("expired")}</p> : null}
            {status.state === "none" ? (
              <ol className="list-decimal space-y-1 pl-5 text-muted-foreground">
                <li>{t("step1")}</li>
                <li>{t("step2")}</li>
                <li>{t("step3")}</li>
              </ol>
            ) : null}
            <div>{create}</div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
