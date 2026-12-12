"use client";

import { DownloadIcon, LoaderCircleIcon, TriangleAlertIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { Fragment, useId, useRef, useState } from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Separator } from "@/components/ui/separator";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { fieldErrors } from "@/lib/api";
import {
  CONFIG_EXPORT_URL,
  importConfig,
  MAX_CONFIG_SIZE,
  previewConfig,
  type ConfigAction,
  type ConfigKind,
  type ConfigReport,
  type ConfigWarning,
  refusalWarnings,
} from "@/lib/config-file";

type State =
  | { kind: "idle" }
  | { kind: "checking" }
  | { kind: "problems"; fields: Record<string, string>; warnings: ConfigWarning[] }
  | { kind: "failed" }
  | { kind: "preview"; file: File; report: ConfigReport }
  | { kind: "importing"; file: File; report: ConfigReport };

const ACTIONS: ConfigAction[] = ["create", "update", "unchanged", "skip"];

// The order an import writes them in.
const KINDS: ConfigKind[] = ["channel", "monitor", "status_page", "maintenance_window"];

const BADGE: Record<ConfigAction, "default" | "secondary" | "outline" | "destructive"> = {
  create: "default",
  update: "secondary",
  unchanged: "outline",
  skip: "destructive",
};

// The config file: download it, or pick one to import. An import is
// previewed first, and applied only when the admin confirms.
export function ConfigFileCard() {
  const t = useTranslations("ConfigFile");
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const [state, setState] = useState<State>({ kind: "idle" });

  function reset() {
    setState({ kind: "idle" });
    if (input.current) input.current.value = "";
  }

  async function check(file: File) {
    if (file.size > MAX_CONFIG_SIZE) {
      setState({ kind: "problems", fields: { $: t("tooLarge") }, warnings: [] });
      return;
    }
    setState({ kind: "checking" });
    try {
      setState({ kind: "preview", file, report: await previewConfig(file) });
    } catch (err) {
      const fields = fieldErrors(err);
      setState(
        Object.keys(fields).length > 0 ? { kind: "problems", fields, warnings: refusalWarnings(err) } : { kind: "failed" },
      );
    }
  }

  async function apply(file: File, report: ConfigReport) {
    setState({ kind: "importing", file, report });
    try {
      const done = await importConfig(file);
      toast.success(
        t("imported", {
          create: done.counts.create ?? 0,
          update: done.counts.update ?? 0,
          unchanged: done.counts.unchanged ?? 0,
        }),
      );
      reset();
    } catch (err) {
      const fields = fieldErrors(err);
      if (Object.keys(fields).length > 0) {
        setState({ kind: "problems", fields, warnings: refusalWarnings(err) });
      } else {
        toast.error(t("importFailed"));
        setState({ kind: "preview", file, report });
      }
    }
  }

  return (
    <Card className="max-w-2xl">
      <CardHeader>
        <CardTitle>{t("title")}</CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-6">
        <div>
          <Button variant="outline" asChild>
            <a href={CONFIG_EXPORT_URL} download>
              <DownloadIcon aria-hidden />
              {t("download")}
            </a>
          </Button>
        </div>
        <Separator />
        <Field>
          <FieldLabel htmlFor={id}>{t("file")}</FieldLabel>
          <Input
            id={id}
            ref={input}
            type="file"
            accept=".json,application/json"
            disabled={state.kind === "checking" || state.kind === "importing"}
            onChange={(e) => {
              const file = e.target.files?.[0];
              if (file) void check(file);
              else reset();
            }}
            aria-describedby={`${id}-hint`}
          />
          <FieldDescription id={`${id}-hint`}>{t("fileHint")}</FieldDescription>
        </Field>

        {state.kind === "checking" ? (
          <p className="inline-flex items-center gap-2 text-sm text-muted-foreground" role="status">
            <LoaderCircleIcon className="size-4 animate-spin" aria-hidden />
            {t("checking")}
          </p>
        ) : null}

        {state.kind === "failed" ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>{t("checkFailed")}</AlertTitle>
          </Alert>
        ) : null}

        {state.kind === "problems" ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>{t("problemsTitle")}</AlertTitle>
            <AlertDescription>
              <p>{t("problemsDescription")}</p>
              <ul className="mt-2 flex flex-col gap-1">
                {Object.entries(state.fields)
                  .sort(([a], [b]) => a.localeCompare(b))
                  .map(([path, message]) => (
                    <li key={path}>
                      <code className="font-mono text-xs">{path}</code>: {message}
                    </li>
                  ))}
              </ul>
              {state.warnings.length > 0 ? (
                <>
                  <p className="mt-3">{t("problemsWarnings")}</p>
                  <ul className="mt-2 flex flex-col gap-1">
                    {state.warnings.map((w) => (
                      <li key={`${w.at} ${w.message}`}>
                        <code className="font-mono text-xs">{w.at}</code>: {w.message}
                      </li>
                    ))}
                  </ul>
                </>
              ) : null}
            </AlertDescription>
          </Alert>
        ) : null}

        {state.kind === "preview" || state.kind === "importing" ? (
          <Preview
            report={state.report}
            importing={state.kind === "importing"}
            onImport={() => void apply(state.file, state.report)}
            onCancel={reset}
          />
        ) : null}
      </CardContent>
    </Card>
  );
}

function Preview({
  report,
  importing,
  onImport,
  onCancel,
}: {
  report: ConfigReport;
  importing: boolean;
  onImport: () => void;
  onCancel: () => void;
}) {
  const t = useTranslations("ConfigFile");
  const changes = (report.counts.create ?? 0) + (report.counts.update ?? 0);

  return (
    <section className="flex flex-col gap-4" aria-label={t("previewTitle")}>
      <h3 className="font-medium">{t("previewTitle")}</h3>
      <p className="text-sm">
        {ACTIONS.filter((a) => report.counts[a])
          .map((a) => t(`count.${a}`, { n: report.counts[a] ?? 0 }))
          .join(" · ") || t("empty")}
      </p>

      {report.items.length > 0 ? (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t("nameColumn")}</TableHead>
              <TableHead>{t("actionColumn")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {KINDS.filter((kind) => report.items.some((item) => item.kind === kind)).map((kind) => (
              <Fragment key={kind}>
                <TableRow className="hover:bg-transparent">
                  <TableHead colSpan={2} scope="colgroup" className="pt-4 text-muted-foreground">
                    {t(`kind.${kind}`)}
                  </TableHead>
                </TableRow>
                {report.items
                  .filter((item) => item.kind === kind)
                  .map((item) => (
                    <TableRow key={item.at}>
                      <TableCell>
                        {item.name} <span className="font-mono text-xs text-muted-foreground">{item.ref}</span>
                      </TableCell>
                      <TableCell>
                        <Badge variant={BADGE[item.action]}>{t(`action.${item.action}`)}</Badge>
                      </TableCell>
                    </TableRow>
                  ))}
              </Fragment>
            ))}
          </TableBody>
        </Table>
      ) : null}

      {report.secrets.length > 0 ? (
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>{t("secretsTitle")}</AlertTitle>
          <AlertDescription>
            <p>{t("secretsDescription")}</p>
            <ul className="mt-2 flex flex-col gap-1">
              {report.secrets.map((s) => (
                <li key={s.at}>
                  {t("secret", { name: s.name, path: s.path })}{" "}
                  <code className="font-mono text-xs">{s.at}</code>
                </li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      ) : null}

      {report.warnings.length > 0 ? (
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>{t("warningsTitle")}</AlertTitle>
          <AlertDescription>
            <ul className="flex flex-col gap-1">
              {report.warnings.map((w) => (
                <li key={`${w.at} ${w.message}`}>
                  <code className="font-mono text-xs">{w.at}</code>: {w.message}
                </li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      ) : null}

      <div className="flex flex-wrap gap-2">
        <Button onClick={onImport} disabled={importing || changes === 0}>
          {importing ? <LoaderCircleIcon className="animate-spin" aria-hidden /> : null}
          {changes === 0 ? t("nothingToImport") : t("import", { n: changes })}
        </Button>
        <Button variant="ghost" onClick={onCancel} disabled={importing}>
          {t("cancel")}
        </Button>
      </div>
    </section>
  );
}
