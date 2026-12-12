"use client";

import { DownloadIcon, LoaderCircleIcon, TriangleAlertIcon } from "lucide-react";
import { useFormatter, useLocale, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { SettingsForm } from "@/components/settings/settings-form";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { formatBytes } from "@/lib/restore";
import { getSchedule, saveSchedule, scheduledFileURL, type ScheduleView } from "@/lib/transfer";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; view: ScheduleView };

// Scheduled exports: the schedule, how the last one went, and the files
// on the server, to download.
export function ScheduledExportsCard() {
  const t = useTranslations("ScheduledExports");
  const format = useFormatter();
  const locale = useLocale();
  const [state, setState] = useState<State>({ kind: "loading" });
  // A new key starts the form over with the saved values, sources and masks.
  const [saves, setSaves] = useState(0);

  const load = useCallback(() => {
    let cancelled = false;
    getSchedule()
      .then((view) => !cancelled && setState({ kind: "ready", view }))
      .catch(() => !cancelled && setState({ kind: "failed" }));
    return () => {
      cancelled = true;
    };
  }, []);
  useEffect(load, [load]);

  const when = (iso: string) => format.dateTime(new Date(iso), { dateStyle: "medium", timeStyle: "short" });

  async function save(settings: Parameters<typeof saveSchedule>[0]) {
    const view = await saveSchedule(settings);
    setState({ kind: "ready", view });
    setSaves((n) => n + 1);
  }

  let body: React.ReactNode;
  if (state.kind === "loading") {
    body = <Skeleton className="h-64 w-full" aria-busy />;
  } else if (state.kind === "failed") {
    body = (
      <div className="flex flex-col items-start gap-4">
        <p className="text-muted-foreground">{t("loadFailed")}</p>
        <Button
          variant="outline"
          onClick={() => {
            setState({ kind: "loading" });
            load();
          }}
        >
          {t("retry")}
        </Button>
      </div>
    );
  } else if (!state.view.available) {
    body = <p className="text-sm text-muted-foreground">{t("unavailable")}</p>;
  } else {
    const { view } = state;
    const last = view.last_run;
    body = (
      <div className="flex flex-col gap-6">
        {last?.error ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>{t("lastFailed", { when: when(last.started_at) })}</AlertTitle>
            <AlertDescription>{last.error}</AlertDescription>
          </Alert>
        ) : null}
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-1 text-sm">
          <dt className="text-muted-foreground">{t("lastRun")}</dt>
          <dd>
            {!last ? (
              t("never")
            ) : last.finished_at === null ? (
              <span className="inline-flex items-center gap-1.5">
                <LoaderCircleIcon className="size-3.5 animate-spin" aria-hidden />
                {t("running", { when: when(last.started_at) })}
              </span>
            ) : last.error ? (
              t("failedAt", { when: when(last.started_at) })
            ) : (
              when(last.started_at)
            )}
          </dd>
          <dt className="text-muted-foreground">{t("nextRun")}</dt>
          <dd>{view.next_run ? when(view.next_run) : t("off")}</dd>
        </dl>

        <SettingsForm key={saves} settings={view.settings} save={save} onSaved={() => toast.success(t("saved"))} showSource />

        <div className="flex flex-col gap-2">
          <h3 className="text-sm font-medium">{t("filesTitle")}</h3>
          {view.files_error ? (
            <Alert variant="warning">
              <TriangleAlertIcon />
              <AlertDescription>{t("filesError", { error: view.files_error })}</AlertDescription>
            </Alert>
          ) : view.files.length === 0 ? (
            <p className="text-sm text-muted-foreground">{t("noFiles")}</p>
          ) : (
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t("fileCreated")}</TableHead>
                  <TableHead>{t("fileSize")}</TableHead>
                  <TableHead>
                    <span className="sr-only">{t("download")}</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {view.files.map((file) => (
                  <TableRow key={file.name}>
                    <TableCell>
                      <span className="block">{when(file.created_at)}</span>
                      <span className="block font-mono text-xs text-muted-foreground">{file.name}</span>
                    </TableCell>
                    <TableCell>{formatBytes(file.size, locale)}</TableCell>
                    <TableCell className="text-right">
                      <Button asChild variant="outline" size="sm">
                        <a href={scheduledFileURL(file.name)} download={file.name}>
                          <DownloadIcon aria-hidden />
                          {t("download")}
                        </a>
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </div>
      </div>
    );
  }

  return (
    <Card className="max-w-2xl">
      <CardHeader>
        <CardTitle>{t("title")}</CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent>{body}</CardContent>
    </Card>
  );
}
