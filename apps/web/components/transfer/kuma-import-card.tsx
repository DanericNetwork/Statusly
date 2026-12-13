"use client";

import { CheckIcon, CopyIcon, LoaderCircleIcon, TriangleAlertIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { Fragment, useId, useRef, useState } from "react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { useAgentSummaries } from "@/hooks/use-agent-summaries";
import { errorCode, fieldErrors } from "@/lib/api";
import type { ConfigAction, ConfigKind } from "@/lib/config-file";
import { importKuma, MAX_KUMA_SIZE, previewKuma, type KumaReport } from "@/lib/kuma-import";

type State =
  | { kind: "idle" }
  | { kind: "checking" }
  | { kind: "refused"; message: string; fields: Record<string, string> }
  | { kind: "failed" }
  | { kind: "preview"; file: File; report: KumaReport }
  | { kind: "importing"; file: File; report: KumaReport }
  | { kind: "done"; report: KumaReport };

// The agent select's item for none; a select item can't be empty, and no
// agent name holds a NUL.
const NO_AGENT = "\u0000";

const ACTIONS: ConfigAction[] = ["create", "update", "unchanged", "skip"];
const KINDS: ConfigKind[] = ["channel", "monitor", "status_page", "maintenance_window"];
const BADGE: Record<ConfigAction, "default" | "secondary" | "outline" | "destructive"> = {
  create: "default",
  update: "secondary",
  unchanged: "outline",
  skip: "destructive",
};

// Import from Uptime Kuma: pick its kuma.db or JSON backup, see what the
// import makes of it, and import it once the admin confirms.
export function KumaImportCard() {
  const t = useTranslations("KumaImport");
  const id = useId();
  const input = useRef<HTMLInputElement>(null);
  const agents = useAgentSummaries();
  const [dockerAgent, setDockerAgent] = useState("");
  const [state, setState] = useState<State>({ kind: "idle" });
  const busy = state.kind === "checking" || state.kind === "importing";

  function reset() {
    setState({ kind: "idle" });
    if (input.current) input.current.value = "";
  }

  function refusal(err: unknown): State {
    const code = errorCode(err);
    if (code === "not_kuma") return { kind: "refused", message: t("notKuma"), fields: {} };
    if (code === "kuma_mariadb") return { kind: "refused", message: t("mariadb"), fields: {} };
    if (code === "too_large") return { kind: "refused", message: t("tooLarge"), fields: {} };
    const fields = fieldErrors(err);
    if (Object.keys(fields).length > 0) return { kind: "refused", message: t("problems"), fields };
    return { kind: "failed" };
  }

  async function check(file: File, agent: string) {
    if (file.size > MAX_KUMA_SIZE) {
      setState({ kind: "refused", message: t("tooLarge"), fields: {} });
      return;
    }
    setState({ kind: "checking" });
    try {
      setState({ kind: "preview", file, report: await previewKuma(file, agent) });
    } catch (err) {
      setState(refusal(err));
    }
  }

  async function apply(file: File, report: KumaReport) {
    setState({ kind: "importing", file, report });
    try {
      const done = await importKuma(file, dockerAgent);
      toast.success(t("imported", { create: done.counts.create ?? 0, update: done.counts.update ?? 0 }));
      if (input.current) input.current.value = "";
      setState({ kind: "done", report: done });
    } catch (err) {
      const next = refusal(err);
      if (next.kind === "failed") {
        toast.error(t("importFailed"));
        setState({ kind: "preview", file, report });
      } else {
        setState(next);
      }
    }
  }

  const hasAgents = (agents?.length ?? 0) > 0;

  return (
    <Card className="max-w-2xl">
      <CardHeader>
        <CardTitle>{t("title")}</CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-6">
        <section aria-labelledby={`${id}-guide`} className="flex flex-col gap-2 text-sm">
          <h3 id={`${id}-guide`} className="font-medium">
            {t("guideTitle")}
          </h3>
          <ul className="flex list-disc flex-col gap-1 pl-5 text-muted-foreground">
            <li>{t("guideDb")}</li>
            <li>{t("guideStop")}</li>
            <li>{t("guideBackup")}</li>
            <li>{t("guideMariadb")}</li>
            <li>{t("guideHistory")}</li>
          </ul>
        </section>

        {hasAgents ? (
          <Field>
            <FieldLabel htmlFor={`${id}-agent`}>{t("dockerAgent")}</FieldLabel>
            <Select
              value={dockerAgent === "" ? NO_AGENT : dockerAgent}
              disabled={busy}
              onValueChange={(v) => {
                const agent = v === NO_AGENT ? "" : v;
                setDockerAgent(agent);
                if (state.kind === "preview") void check(state.file, agent);
              }}
            >
              <SelectTrigger id={`${id}-agent`} className="w-full" aria-describedby={`${id}-agent-hint`}>
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectItem value={NO_AGENT}>{t("noDockerAgent")}</SelectItem>
                {agents?.map((a) => (
                  <SelectItem key={a.id} value={a.name}>
                    {a.name}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <FieldDescription id={`${id}-agent-hint`}>{t("dockerAgentHint")}</FieldDescription>
          </Field>
        ) : null}

        <Field>
          <FieldLabel htmlFor={id}>{t("file")}</FieldLabel>
          <Input
            id={id}
            ref={input}
            type="file"
            accept=".db,.sqlite,.json,application/json,application/vnd.sqlite3,application/x-sqlite3"
            disabled={busy}
            onChange={(e) => {
              const file = e.target.files?.[0];
              if (file) void check(file, dockerAgent);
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

        {state.kind === "refused" ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>{state.message}</AlertTitle>
            {Object.keys(state.fields).length > 0 ? (
              <AlertDescription>
                <ul className="mt-2 flex flex-col gap-1">
                  {Object.entries(state.fields)
                    .sort(([a], [b]) => a.localeCompare(b))
                    .map(([where, message]) => (
                      <li key={where}>
                        {where}: {message}
                      </li>
                    ))}
                </ul>
              </AlertDescription>
            ) : null}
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

        {state.kind === "done" ? <Done report={state.report} onClose={reset} /> : null}
      </CardContent>
    </Card>
  );
}

function Summary({ report }: { report: KumaReport }) {
  const t = useTranslations("KumaImport");
  const c = useTranslations("ConfigFile");
  return (
    <>
      <p className="text-sm text-muted-foreground">
        {t(`source.${report.source.format}`, { version: report.source.version || "1.x" })}
      </p>
      <p className="text-sm">
        {ACTIONS.filter((a) => report.counts[a])
          .map((a) => c(`count.${a}`, { n: report.counts[a] ?? 0 }))
          .concat(report.skipped.length > 0 ? [t("notImported", { n: report.skipped.length })] : [])
          .join(" · ") || t("empty")}
      </p>
    </>
  );
}

function Preview({
  report,
  importing,
  onImport,
  onCancel,
}: {
  report: KumaReport;
  importing: boolean;
  onImport: () => void;
  onCancel: () => void;
}) {
  const t = useTranslations("KumaImport");
  const c = useTranslations("ConfigFile");
  const changes = (report.counts.create ?? 0) + (report.counts.update ?? 0);

  return (
    <section className="flex flex-col gap-4" aria-label={t("previewTitle")}>
      <h3 className="font-medium">{t("previewTitle")}</h3>
      <Summary report={report} />

      {report.items.length > 0 ? (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{c("nameColumn")}</TableHead>
              <TableHead>{c("actionColumn")}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {KINDS.filter((kind) => report.items.some((item) => item.kind === kind)).map((kind) => (
              <Fragment key={kind}>
                <TableRow className="hover:bg-transparent">
                  <TableHead colSpan={2} scope="colgroup" className="pt-4 text-muted-foreground">
                    {c(`kind.${kind}`)}
                  </TableHead>
                </TableRow>
                {report.items
                  .filter((item) => item.kind === kind)
                  .map((item) => (
                    <TableRow key={item.at}>
                      <TableCell>{item.name}</TableCell>
                      <TableCell>
                        <Badge variant={BADGE[item.action]}>{c(`action.${item.action}`)}</Badge>
                      </TableCell>
                    </TableRow>
                  ))}
              </Fragment>
            ))}
          </TableBody>
        </Table>
      ) : null}

      <Alert>
        <AlertDescription>{t("noHistory")}</AlertDescription>
      </Alert>

      {report.push.length > 0 ? (
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>{t("pushTitle")}</AlertTitle>
          <AlertDescription>
            <p>{t("pushPreview")}</p>
            <ul className="mt-2 flex list-disc flex-col gap-1 pl-5">
              {report.push.map((p) => (
                <li key={p.ref}>{p.name}</li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      ) : null}

      <Listing title={t("skippedTitle")} rows={report.skipped.map((s) => ({ kind: s.kind, name: s.name, text: s.reason }))} />
      <Listing title={t("notesTitle")} rows={report.notes.map((n) => ({ kind: n.kind, name: n.name, text: n.message }))} />
      <Listing
        title={c("warningsTitle")}
        rows={report.warnings.map((w) => ({ kind: null, name: w.at, text: w.message }))}
      />

      <div className="flex flex-wrap gap-2">
        <Button onClick={onImport} disabled={importing || changes === 0}>
          {importing ? <LoaderCircleIcon className="animate-spin" aria-hidden /> : null}
          {changes === 0 ? c("nothingToImport") : c("import", { n: changes })}
        </Button>
        <Button variant="ghost" onClick={onCancel} disabled={importing}>
          {c("cancel")}
        </Button>
      </div>
    </section>
  );
}

// Listing groups rows by kind, under the same headings as the table.
function Listing({
  title,
  rows,
}: {
  title: string;
  rows: { kind: ConfigKind | null; name: string; text: string }[];
}) {
  const c = useTranslations("ConfigFile");
  if (rows.length === 0) return null;
  const groups: (ConfigKind | null)[] = [...KINDS, null].filter((kind) => rows.some((r) => r.kind === kind));
  return (
    <section className="flex flex-col gap-2 text-sm" aria-label={title}>
      <h4 className="font-medium">{title}</h4>
      {groups.map((kind) => (
        <div key={kind ?? "other"} className="flex flex-col gap-1">
          {kind ? <p className="text-muted-foreground">{c(`kind.${kind}`)}</p> : null}
          <ul className="flex flex-col gap-1">
            {rows
              .filter((r) => r.kind === kind)
              .map((r, i) => (
                <li key={`${r.name} ${i}`}>
                  <span className="font-medium">{r.name}</span>: {r.text}
                </li>
              ))}
          </ul>
        </div>
      ))}
    </section>
  );
}

function Done({ report, onClose }: { report: KumaReport; onClose: () => void }) {
  const t = useTranslations("KumaImport");
  return (
    <section className="flex flex-col gap-4" aria-label={t("doneTitle")}>
      <h3 className="font-medium">{t("doneTitle")}</h3>
      <Summary report={report} />
      {report.push.length > 0 ? (
        <div className="flex flex-col gap-2 text-sm">
          <p>{t("pushDone")}</p>
          <ul className="flex flex-col gap-2">
            {report.push.map((p) => (
              <li key={p.ref} className="flex flex-col gap-1">
                <span className="font-medium">{p.name}</span>
                {p.url ? <PushURL url={p.url} /> : <span className="text-muted-foreground">{t("pushNoURL")}</span>}
              </li>
            ))}
          </ul>
        </div>
      ) : null}
      <div>
        <Button variant="outline" onClick={onClose}>
          {t("close")}
        </Button>
      </div>
    </section>
  );
}

function PushURL({ url }: { url: string }) {
  const t = useTranslations("KumaImport");
  const [copied, setCopied] = useState(false);
  return (
    <span className="flex items-center gap-2">
      <code className="min-w-0 truncate rounded bg-muted px-2 py-1 font-mono text-xs">{url}</code>
      <Button
        variant="ghost"
        size="icon"
        aria-label={t("copy")}
        onClick={() => {
          void navigator.clipboard?.writeText(url).then(() => setCopied(true));
        }}
      >
        {copied ? <CheckIcon aria-hidden /> : <CopyIcon aria-hidden />}
      </Button>
    </span>
  );
}
