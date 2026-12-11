"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { ArrowLeftIcon, MoreHorizontalIcon, PencilIcon, SearchXIcon, Trash2Icon } from "lucide-react";
import Link from "next/link";
import { useRouter } from "next/navigation";
import { useFormatter, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { FormProvider, useForm } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors } from "@/components/form-field";
import { ImpactBadge, StatusBadge } from "@/components/incidents/badges";
import { IncidentMarkdown } from "@/components/incidents/markdown";
import { SelectField, TextareaField } from "@/components/monitors/fields";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { FieldGroup } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError, errorCode } from "@/lib/api";
import {
  deleteIncident,
  deleteUpdate,
  editUpdate,
  getIncident,
  postUpdate,
  STATUSES,
  updateSchema,
  type IncidentDetail,
  type IncidentUpdate,
  type UpdateValues,
} from "@/lib/incidents";

import { EditIncidentDialog } from "./edit-incident-dialog";

type State = { kind: "loading" } | { kind: "missing" } | { kind: "failed" } | { kind: "ready"; incident: IncidentDetail };

const UPDATE_FIELDS = ["status", "message"] as const;

// One incident: its details, a form to post an update, and its updates,
// newest first. `id` is the route's, unchecked.
export function IncidentTimeline({ id: rawId }: { id: string }) {
  const id = /^[1-9]\d*$/.test(rawId) ? Number(rawId) : null;
  const t = useTranslations("Incident");
  const [state, setState] = useState<State>(id === null ? { kind: "missing" } : { kind: "loading" });

  const load = useCallback(() => {
    if (id === null) return;
    getIncident(id).then(
      (incident) => setState({ kind: "ready", incident }),
      (err: unknown) => setState(err instanceof ApiError && err.status === 404 ? { kind: "missing" } : { kind: "failed" }),
    );
  }, [id]);

  useEffect(load, [load]);

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-6" aria-busy>
        <Skeleton className="h-16 w-full" />
        <Skeleton className="h-40 w-full" />
        <Skeleton className="h-64 w-full" />
      </div>
    );
  }

  if (state.kind === "missing") {
    return (
      <Empty className="border border-dashed border-input bg-card/50 py-16">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <SearchXIcon />
          </EmptyMedia>
          <EmptyTitle>{t("notFound")}</EmptyTitle>
          <EmptyDescription>{t("notFoundDescription")}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button variant="outline" asChild>
            <Link href="/incidents">{t("back")}</Link>
          </Button>
        </EmptyContent>
      </Empty>
    );
  }

  if (state.kind === "failed") {
    return (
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
  }

  return (
    <IncidentView incident={state.incident} onChange={(incident) => setState({ kind: "ready", incident })} />
  );
}

function IncidentView({ incident, onChange }: { incident: IncidentDetail; onChange: (incident: IncidentDetail) => void }) {
  const t = useTranslations("Incident");
  const format = useFormatter();
  const router = useRouter();
  const [editorOpen, setEditorOpen] = useState(false);
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [editing, setEditing] = useState<number | null>(null);
  const [removing, setRemoving] = useState<IncidentUpdate | null>(null);
  const [removeOpen, setRemoveOpen] = useState(false);
  const when = (at: string) => format.dateTime(new Date(at), { dateStyle: "medium", timeStyle: "short" });

  async function remove() {
    try {
      await deleteIncident(incident.id);
      toast.success(t("deletedToast", { title: incident.title }));
      router.push("/incidents");
    } catch {
      toast.error(t("failed"));
    }
  }

  async function removeUpdate() {
    if (!removing) return;
    try {
      onChange(await deleteUpdate(incident.id, removing.id));
      toast.success(t("updateDeletedToast"));
    } catch (err) {
      toast.error(errorCode(err) === "last_update" ? t("lastUpdate") : t("failed"));
    }
  }

  return (
    <div className="flex flex-col gap-8">
      <div className="flex flex-col gap-4">
        <Link
          href="/incidents"
          className="flex w-fit items-center gap-1.5 text-sm text-muted-foreground transition-colors hover:text-foreground"
        >
          <ArrowLeftIcon className="size-4" />
          {t("back")}
        </Link>
        <div className="flex flex-col gap-4 md:flex-row md:items-start md:justify-between">
          <div className="flex min-w-0 flex-col gap-2">
            <h1 className="font-heading text-xl font-medium tracking-tight break-words">{incident.title}</h1>
            <div className="flex flex-wrap items-center gap-2">
              <StatusBadge status={incident.status} />
              <ImpactBadge impact={incident.impact} />
            </div>
            <p className="flex flex-wrap gap-x-4 gap-y-1 text-sm text-muted-foreground">
              <span>{t("startedAt", { at: when(incident.started_at) })}</span>
              {incident.resolved_at && <span>{t("resolvedAt", { at: when(incident.resolved_at) })}</span>}
            </p>
          </div>
          <div className="flex shrink-0 gap-2">
            <Button variant="outline" size="sm" onClick={() => setEditorOpen(true)}>
              <PencilIcon />
              {t("edit")}
            </Button>
            <Button variant="outline" size="sm" onClick={() => setConfirmOpen(true)}>
              <Trash2Icon />
              {t("delete")}
            </Button>
          </div>
        </div>
        <dl className="grid gap-4 text-sm md:grid-cols-2">
          <div className="flex flex-col gap-1">
            <dt className="label-caps text-muted-foreground">{t("affectedMonitors")}</dt>
            <dd className="flex flex-wrap gap-x-3 gap-y-1">
              {incident.monitors.length === 0
                ? t("none")
                : incident.monitors.map((m) => (
                    <Link key={m.id} href={`/monitors/${m.id}`} className="hover:underline">
                      {m.name}
                    </Link>
                  ))}
            </dd>
          </div>
          <div className="flex flex-col gap-1">
            <dt className="label-caps text-muted-foreground">{t("statusPages")}</dt>
            <dd className="flex flex-wrap gap-x-3 gap-y-1">
              {incident.status_pages.length === 0
                ? t("none")
                : incident.status_pages.map((p) => (
                    <Link key={p.id} href={`/status-pages/${p.id}`} className="hover:underline">
                      {p.title}
                    </Link>
                  ))}
            </dd>
          </div>
        </dl>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>{t("postTitle")}</CardTitle>
        </CardHeader>
        <CardContent>
          <PostUpdateForm key={incident.updates.length} incident={incident} onPosted={onChange} />
        </CardContent>
      </Card>

      <section aria-labelledby="updates" className="flex flex-col gap-3">
        <h2 id="updates" className="label-caps text-muted-foreground">
          {t("updates")}
        </h2>
        <ol aria-labelledby="updates" className="flex flex-col border bg-card shadow-node">
          {incident.updates.toReversed().map((update) => (
            <li key={update.id} className="flex flex-col gap-3 border-b p-4 last:border-b-0">
              {editing === update.id ? (
                <EditUpdateForm
                  incidentId={incident.id}
                  update={update}
                  onSaved={(saved) => {
                    onChange(saved);
                    setEditing(null);
                  }}
                  onCancel={() => setEditing(null)}
                />
              ) : (
                <>
                  <div className="flex items-start justify-between gap-3">
                    <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                      <StatusBadge status={update.status} />
                      <time dateTime={update.created_at}>{when(update.created_at)}</time>
                      <span>{update.author?.email ?? t("formerUser")}</span>
                    </div>
                    <DropdownMenu modal={false}>
                      <DropdownMenuTrigger asChild>
                        <Button variant="ghost" size="icon-sm" aria-label={t("updateActions")}>
                          <MoreHorizontalIcon />
                        </Button>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end" className="min-w-40">
                        <DropdownMenuItem onSelect={() => setEditing(update.id)}>
                          <PencilIcon />
                          {t("edit")}
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          variant="destructive"
                          onSelect={() => {
                            setRemoving(update);
                            setRemoveOpen(true);
                          }}
                        >
                          <Trash2Icon />
                          {t("delete")}
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </div>
                  <IncidentMarkdown>{update.message}</IncidentMarkdown>
                </>
              )}
            </li>
          ))}
        </ol>
      </section>

      <EditIncidentDialog
        open={editorOpen}
        onOpenChange={setEditorOpen}
        incident={incident}
        onSaved={(saved) => {
          onChange(saved);
          setEditorOpen(false);
        }}
      />

      <AlertDialog open={confirmOpen} onOpenChange={setConfirmOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("deleteTitle", { title: incident.title })}</AlertDialogTitle>
            <AlertDialogDescription>{t("deleteDescription")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void remove()}>
              {t("delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>

      <AlertDialog open={removeOpen} onOpenChange={setRemoveOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t("deleteUpdateTitle")}</AlertDialogTitle>
            <AlertDialogDescription>{t("deleteUpdateDescription")}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t("cancel")}</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={() => void removeUpdate()}>
              {t("delete")}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}

function useStatusOptions() {
  const t = useTranslations("Incidents");
  return STATUSES.map((s) => ({ value: s, label: t(`status.${s}`) }));
}

// Posts an update. Its status starts at the incident's current one. The
// form is keyed by the number of updates, so it starts empty after a post.
function PostUpdateForm({ incident, onPosted }: { incident: IncidentDetail; onPosted: (incident: IncidentDetail) => void }) {
  const t = useTranslations("Incident");
  const statusOptions = useStatusOptions();
  const form = useForm<UpdateValues>({
    resolver: zodResolver(updateSchema),
    defaultValues: { status: incident.status, message: "" },
  });

  async function submit(values: UpdateValues) {
    try {
      const next = await postUpdate(incident.id, values);
      toast.success(t("postedToast"));
      onPosted(next);
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, UPDATE_FIELDS)) toast.error(t("failed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex flex-col gap-4">
        <FieldGroup>
          <SelectField name="status" label={t("status")} options={statusOptions} />
          <TextareaField name="message" label={t("message")} description={t("markdownHint")} rows={4} prose />
        </FieldGroup>
        <Button type="submit" className="self-start" disabled={form.formState.isSubmitting}>
          {t("post")}
        </Button>
      </form>
    </FormProvider>
  );
}

// Edits one update in place. Only what changed is sent.
function EditUpdateForm({
  incidentId,
  update,
  onSaved,
  onCancel,
}: {
  incidentId: number;
  update: IncidentUpdate;
  onSaved: (incident: IncidentDetail) => void;
  onCancel: () => void;
}) {
  const t = useTranslations("Incident");
  const statusOptions = useStatusOptions();
  const form = useForm<UpdateValues>({
    resolver: zodResolver(updateSchema),
    defaultValues: { status: update.status, message: update.message },
  });

  async function submit(values: UpdateValues) {
    const input = {
      ...(values.status !== update.status && { status: values.status }),
      ...(values.message !== update.message && { message: values.message }),
    };
    if (Object.keys(input).length === 0) {
      onCancel();
      return;
    }
    try {
      onSaved(await editUpdate(incidentId, update.id, input));
      toast.success(t("updateSavedToast"));
    } catch (err) {
      if (!applyFieldErrors(err, form.setError, UPDATE_FIELDS)) toast.error(t("failed"));
    }
  }

  return (
    <FormProvider {...form}>
      <form onSubmit={form.handleSubmit(submit)} noValidate className="flex flex-col gap-4">
        <FieldGroup>
          <SelectField name="status" label={t("status")} options={statusOptions} />
          <TextareaField name="message" label={t("message")} description={t("markdownHint")} rows={4} prose />
        </FieldGroup>
        <div className="flex gap-2">
          <Button type="submit" size="sm" disabled={form.formState.isSubmitting}>
            {t("save")}
          </Button>
          <Button type="button" size="sm" variant="outline" onClick={onCancel}>
            {t("cancel")}
          </Button>
        </div>
      </form>
    </FormProvider>
  );
}
