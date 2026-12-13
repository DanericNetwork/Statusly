"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { ArrowLeftIcon, SearchXIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useCallback, useEffect, useId, useState } from "react";
import { FormProvider, useForm, useWatch } from "react-hook-form";
import { toast } from "sonner";

import { SwitchField, TextInputField } from "@/components/monitors/fields";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { FieldDescription, FieldGroup, FieldLegend, FieldSet } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError, fieldErrors } from "@/lib/api";
import { ACCESS, listDisplays, type Display } from "@/lib/displays";
import {
  createRotationToken,
  getRotation,
  listRotationTokens,
  publicRotationPath,
  revokeRotationToken,
  rotationSchema,
  rotationValuesFrom,
  tokenRotationPath,
  updateRotation,
  type Rotation,
  type RotationItem,
  type RotationValues,
} from "@/lib/rotations";

import { ChoiceField } from "../../choice-field";
import { TokenLinks } from "../../[id]/screen-links";

import { ItemsEditor, itemProblems } from "./items-editor";

type Loaded = { rotation: Rotation; displays: Display[] };
type State = { kind: "loading" } | { kind: "missing" } | { kind: "failed" } | ({ kind: "ready" } & Loaded);

const FIELDS: (keyof RotationValues)[] = ["name", "slug", "access", "stop_on_problem"];

// One rotation: its settings, its displays in order, and its links. `id`
// is the route's, unchecked.
export function RotationEditor({ id: rawId }: { id: string }) {
  const id = /^[1-9]\d*$/.test(rawId) ? Number(rawId) : null;
  const t = useTranslations("RotationEditor");
  const [state, setState] = useState<State>(id === null ? { kind: "missing" } : { kind: "loading" });

  const load = useCallback(() => {
    if (id === null) return;
    Promise.all([getRotation(id), listDisplays()]).then(
      ([rotation, displays]) => setState({ kind: "ready", rotation, displays }),
      (err: unknown) => setState(err instanceof ApiError && err.status === 404 ? { kind: "missing" } : { kind: "failed" }),
    );
  }, [id]);

  useEffect(load, [load]);

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-6" aria-busy>
        <Skeleton className="h-12 w-72" />
        <Skeleton className="h-96 w-full max-w-3xl" />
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
            <Link href="/admin/displays">{t("back")}</Link>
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

  return <EditorForm rotation={state.rotation} displays={state.displays} />;
}

function sameItems(a: RotationItem[], b: RotationItem[]) {
  return a.length === b.length && a.every((it, i) => it.display_id === b[i].display_id && it.seconds === b[i].seconds);
}

function EditorForm({ rotation: initial, displays }: Loaded) {
  const t = useTranslations("RotationEditor");
  const formId = useId();
  const [rotation, setRotation] = useState(initial);
  const form = useForm<RotationValues>({ resolver: zodResolver(rotationSchema), defaultValues: rotationValuesFrom(initial) });
  const access = useWatch({ control: form.control, name: "access" });
  const [items, setItemsState] = useState<RotationItem[]>(initial.items ?? []);
  const [savedItems, setSavedItems] = useState<RotationItem[]>(initial.items ?? []);
  const [serverErrors, setServerErrors] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);
  const itemsChanged = !sameItems(items, savedItems);
  const dirty = form.formState.isDirty || itemsChanged;
  const byId = new Map(displays.map((d) => [d.id, d]));
  const problems = itemProblems(items, byId, access);

  const setItems = (next: RotationItem[]) => {
    // Changed items no longer match the places the errors name.
    setServerErrors((e) => (Object.keys(e).length > 0 ? {} : e));
    setItemsState(next);
  };

  // Saves the settings and the displays in one go.
  async function submit(v: RotationValues) {
    if (Object.keys(problems).length > 0) return;
    setSaving(true);
    try {
      const saved = await updateRotation(rotation.id, {
        name: v.name.trim(),
        slug: v.slug.trim().toLowerCase(),
        access: v.access,
        stop_on_problem: v.stop_on_problem,
        items,
      });
      setRotation(saved);
      form.reset(rotationValuesFrom(saved));
      const next = saved.items ?? [];
      setItemsState(next);
      setSavedItems(next);
      setServerErrors({});
      toast.success(t("saved", { name: saved.name }));
    } catch (err) {
      const fields = fieldErrors(err);
      const named = FIELDS.filter((name) => fields[name]);
      named.forEach((name, i) => form.setError(name, { type: "server", message: fields[name] }, { shouldFocus: i === 0 }));
      const rest = Object.fromEntries(Object.entries(fields).filter(([key]) => key.startsWith("items")));
      setServerErrors(rest);
      if (named.length === 0 && Object.keys(rest).length === 0) toast.error(t("saveFailed"));
    } finally {
      setSaving(false);
    }
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-4">
        <Button variant="ghost" size="sm" className="-ml-2 self-start" asChild>
          <Link href="/admin/displays">
            <ArrowLeftIcon />
            {t("back")}
          </Link>
        </Button>
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="flex min-w-0 flex-col gap-1">
            <h1 className="font-heading text-xl font-medium tracking-tight">{rotation.name}</h1>
            <p className="font-mono text-xs text-muted-foreground">{rotation.slug}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {dirty && <span className="text-xs text-muted-foreground">{t("unsaved")}</span>}
            <Button type="submit" form={formId} disabled={!dirty || saving}>
              {t("save")}
            </Button>
          </div>
        </div>
      </div>

      <FormProvider {...form}>
        <form id={formId} onSubmit={form.handleSubmit(submit)} noValidate className="flex max-w-3xl min-w-0 flex-col gap-10">
          <FieldGroup>
            <TextInputField name="name" label={t("name")} />
            <TextInputField name="slug" label={t("slug")} description={t("slugDescription")} />
          </FieldGroup>

          <FieldSet>
            <FieldLegend>{t("displays")}</FieldLegend>
            <FieldDescription>{t("displaysDescription")}</FieldDescription>
            <ItemsEditor items={items} setItems={setItems} displays={displays} errors={{ ...serverErrors, ...problems }} />
          </FieldSet>

          <SwitchField name="stop_on_problem" label={t("stopOnProblem")} description={t("stopOnProblemDescription")} />

          <ChoiceField
            name="access"
            legend={t("access")}
            options={ACCESS.map((a) => ({
              value: a,
              title: t(`accessOptions.${a}.name`),
              description: t(`accessOptions.${a}.description`),
            }))}
          />

          {/* The links follow the saved access, not the form's. */}
          <TokenLinks
            target={{
              kind: "rotation",
              id: rotation.id,
              access: rotation.access,
              publicPath: publicRotationPath(rotation.slug),
              tokenPath: tokenRotationPath,
              list: () => listRotationTokens(rotation.id),
              create: (label) => createRotationToken(rotation.id, label),
              revoke: (tokenId) => revokeRotationToken(rotation.id, tokenId),
            }}
          />
        </form>
      </FormProvider>
    </div>
  );
}
