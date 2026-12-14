"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { ArrowLeftIcon, SearchXIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useCallback, useEffect, useId, useMemo, useState, type Dispatch, type SetStateAction } from "react";
import { FormProvider, useForm, useWatch } from "react-hook-form";
import { toast } from "sonner";

import { SelectField, SwitchField, TextInputField } from "@/components/monitors/fields";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { FieldDescription, FieldGroup, FieldLegend, FieldSet } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { listAgents, type Agent } from "@/lib/agents";
import { ApiError, fieldErrors } from "@/lib/api";
import {
  ACCESS,
  DISPLAY_THEMES,
  displaySchema,
  getDisplay,
  inputFrom,
  saveContents,
  SERVER_FIELDS,
  templateContents,
  updateDisplay,
  valuesFrom,
  type Display,
  type DisplayServer,
  type DisplayValues,
  ALERT_REPEATS,
  DISPLAY_ALERTS,
} from "@/lib/displays";
import { monitorSummary, type MonitorSummary } from "@/lib/monitors";
import type { PageGroup } from "@/lib/status-pages";

import { LayoutEditor } from "../../../status-pages/[id]/layout-editor";
import { LayoutMessagesContext } from "../../../status-pages/[id]/layout-messages";
import { sameLayout, toLayout, toLayoutInput, type Layout } from "../../../status-pages/[id]/layout-state";
import { ChoiceField, TemplateField } from "../choice-field";

import { ScreenLinks } from "./screen-links";
import { ServersEditor } from "./servers-editor";

type Loaded = { display: Display; groups: PageGroup[]; servers: DisplayServer[]; monitors: MonitorSummary[]; agents: Agent[] };
type State = { kind: "loading" } | { kind: "missing" } | { kind: "failed" } | ({ kind: "ready" } & Loaded);

type Tab = "general" | "appearance" | "contents";
const TABS: readonly Tab[] = ["general", "appearance", "contents"];

// The tab each form field is on, to open the one with a problem.
const FIELD_TABS: Record<keyof DisplayValues, Tab> = {
  name: "general",
  slug: "general",
  access: "general",
  template: "appearance",
  theme: "appearance",
  low_power: "appearance",
  pixel_shift: "appearance",
  alert: "appearance",
  alert_repeat_minutes: "appearance",
  dim: "appearance",
  dim_start: "appearance",
  dim_end: "appearance",
  dim_time_zone: "appearance",
};
const FIELDS = Object.keys(FIELD_TABS) as (keyof DisplayValues)[];

// One display: its settings and contents in tabs. `id` is the route's,
// unchecked.
export function DisplayEditor({ id: rawId }: { id: string }) {
  const id = /^[1-9]\d*$/.test(rawId) ? Number(rawId) : null;
  const t = useTranslations("DisplayEditor");
  const [state, setState] = useState<State>(id === null ? { kind: "missing" } : { kind: "loading" });

  const load = useCallback(() => {
    if (id === null) return;
    Promise.all([getDisplay(id), monitorSummary(), listAgents()]).then(
      ([{ display, groups, servers }, monitors, { agents }]) => setState({ kind: "ready", display, groups, servers, monitors, agents }),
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

  return <EditorForm {...state} />;
}

function sameServers(a: DisplayServer[], b: DisplayServer[]): boolean {
  return a.length === b.length && a.every((s, i) => s.agent_id === b[i].agent_id);
}

function EditorForm({ display: initialDisplay, groups: initialGroups, servers: initialServers, monitors, agents }: Loaded) {
  const t = useTranslations("DisplayEditor");
  const formId = useId();
  const [display, setDisplay] = useState(initialDisplay);
  const form = useForm<DisplayValues>({ resolver: zodResolver(displaySchema), defaultValues: valuesFrom(initialDisplay) });
  const template = useWatch({ control: form.control, name: "template" });
  const [layout, setLayoutState] = useState<Layout>(() => toLayout(initialGroups));
  const [savedLayout, setSavedLayout] = useState(layout);
  const [servers, setServersState] = useState(initialServers);
  const [savedServers, setSavedServers] = useState(initialServers);
  const [contentsErrors, setContentsErrors] = useState<Record<string, string>>({});
  const [tab, setTab] = useState<Tab>("general");
  const [saving, setSaving] = useState(false);
  const contentsChanged = !sameLayout(layout, savedLayout) || !sameServers(servers, savedServers);
  const dirty = form.formState.isDirty || contentsChanged;
  const shows = templateContents(template);
  const errorTabs = new Set(Object.keys(form.formState.errors).map((name) => FIELD_TABS[name as keyof DisplayValues]));
  if (Object.keys(contentsErrors).length > 0) errorTabs.add("contents");

  // Changed contents no longer match the places the errors name.
  const clearContentsErrors = () => setContentsErrors((e) => (Object.keys(e).length > 0 ? {} : e));
  const setLayout: Dispatch<SetStateAction<Layout>> = (change) => {
    clearContentsErrors();
    setLayoutState(change);
  };
  const setServers = (next: DisplayServer[]) => {
    clearContentsErrors();
    setServersState(next);
  };

  function showFirstError(errors: Partial<Record<string, unknown>>) {
    const first = FIELDS.find((name) => errors[name]);
    if (first) setTab(FIELD_TABS[first]);
  }

  // Puts the backend's field errors on the form's fields. Returns false
  // when it named none of them.
  function applyServerErrors(err: unknown): boolean {
    const named: Partial<Record<keyof DisplayValues, string>> = {};
    for (const [key, message] of Object.entries(fieldErrors(err))) {
      const name = SERVER_FIELDS[key];
      if (name) named[name] = message;
    }
    const names = FIELDS.filter((name) => named[name]);
    names.forEach((name, i) => form.setError(name, { type: "server", message: named[name] }, { shouldFocus: i === 0 }));
    if (names.length > 0) setTab(FIELD_TABS[names[0]]);
    return names.length > 0;
  }

  // Saves the settings and the contents, each only when changed and each
  // on its own, so a problem with one keeps the other.
  async function submit(v: DisplayValues) {
    setSaving(true);
    let settingsFailed = false;
    let contentsFailed = false;
    if (form.formState.isDirty) {
      try {
        const saved = await updateDisplay(display.id, inputFrom(v));
        setDisplay(saved);
        form.reset(valuesFrom(saved));
      } catch (err) {
        settingsFailed = true;
        if (!applyServerErrors(err)) toast.error(t("saveFailed"));
      }
    }
    if (contentsChanged) {
      try {
        const saved = await saveContents(display.id, {
          groups: toLayoutInput(layout),
          servers: servers.map((s) => ({ agent_id: s.agent_id })),
        });
        const next = toLayout(
          saved.groups,
          layout.map((g) => g.key),
        );
        setLayoutState(next);
        setSavedLayout(next);
        setServersState(saved.servers);
        setSavedServers(saved.servers);
      } catch (err) {
        contentsFailed = true;
        const fields = fieldErrors(err);
        if (Object.keys(fields).length === 0) toast.error(t("saveFailed"));
        else {
          setContentsErrors(fields);
          if (!settingsFailed) setTab("contents");
        }
      }
    }
    setSaving(false);
    if (!settingsFailed && !contentsFailed) toast.success(t("saved", { name: form.getValues("name") }));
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
            <h1 className="font-heading text-xl font-medium tracking-tight">{display.name}</h1>
            <p className="font-mono text-xs text-muted-foreground">{display.slug}</p>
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
        <form id={formId} onSubmit={form.handleSubmit(submit, showFirstError)} noValidate className="max-w-3xl min-w-0">
          <Tabs value={tab} onValueChange={(v) => setTab(v as Tab)} className="gap-6">
            <TabsList>
              {TABS.map((name) => (
                <TabsTrigger key={name} value={name}>
                  {t(`tabs.${name}`)}
                  {errorTabs.has(name) && <span className="size-1.5 rounded-full bg-destructive" role="img" aria-label={t("tabHasErrors")} />}
                </TabsTrigger>
              ))}
            </TabsList>
            <TabsContent value="general" forceMount className="data-[state=inactive]:hidden">
              <GeneralTab display={display} />
            </TabsContent>
            <TabsContent value="appearance" forceMount className="data-[state=inactive]:hidden">
              <AppearanceTab />
            </TabsContent>
            <TabsContent value="contents" forceMount className="data-[state=inactive]:hidden">
              <div className="flex flex-col gap-8">
                {shows.monitors && (
                  <FieldSet>
                    <FieldLegend>{t("monitors")}</FieldLegend>
                    <FieldDescription>{t("monitorsDescription")}</FieldDescription>
                    <LayoutMessagesContext value="DisplayLayout">
                      <LayoutEditor layout={layout} setLayout={setLayout} monitors={monitors} errors={contentsErrors} />
                    </LayoutMessagesContext>
                  </FieldSet>
                )}
                {shows.servers && (
                  <FieldSet>
                    <FieldLegend>{t("servers")}</FieldLegend>
                    <FieldDescription>{t("serversDescription")}</FieldDescription>
                    <ServersEditor servers={servers} setServers={setServers} agents={agents} errors={contentsErrors} />
                  </FieldSet>
                )}
              </div>
            </TabsContent>
          </Tabs>
        </form>
      </FormProvider>
    </div>
  );
}

// The general settings, and the links screens open the display by. The
// links follow the saved access, not the form's.
function GeneralTab({ display }: { display: Display }) {
  const t = useTranslations("DisplayEditor");

  return (
    <div className="flex flex-col gap-8">
      <FieldGroup>
        <TextInputField name="name" label={t("name")} />
        <TextInputField name="slug" label={t("slug")} description={t("slugDescription")} />
      </FieldGroup>
      <ChoiceField
        name="access"
        legend={t("access")}
        options={ACCESS.map((access) => ({
          value: access,
          title: t(`accessOptions.${access}.name`),
          description: t(`accessOptions.${access}.description`),
        }))}
      />
      <ScreenLinks display={display} />
    </div>
  );
}

// How the display draws attention to an outage, and how often again.
function AlertFields() {
  const t = useTranslations("DisplayEditor");
  const alert = useWatch({ name: "alert" }) as string;
  const repeat = useWatch({ name: "alert_repeat_minutes" }) as string;
  // One set over the API that isn't offered here stays as it is.
  const repeats = [...new Set([...ALERT_REPEATS, Number(repeat)])].sort((a, b) => a - b);
  return (
    <>
      <SelectField
        name="alert"
        label={t("alert")}
        description={t("alertDescription")}
        options={DISPLAY_ALERTS.map((a) => ({ value: a, label: t(`alerts.${a}`) }))}
      />
      {alert !== "off" && (
        <SelectField
          name="alert_repeat_minutes"
          label={t("alertRepeat")}
          options={repeats.map((m) => ({ value: String(m), label: m === 0 ? t("alertRepeatNever") : t("alertRepeatEvery", { count: m }) }))}
        />
      )}
    </>
  );
}

function AppearanceTab() {
  const t = useTranslations("DisplayEditor");
  const dim = useWatch({ name: "dim" }) as boolean;
  const zones = useTimeZones();

  return (
    <div className="flex flex-col gap-8">
      <TemplateField legend={t("template")} />
      <ChoiceField
        name="theme"
        legend={t("theme")}
        options={DISPLAY_THEMES.map((theme) => ({ value: theme, title: t(`themes.${theme}`) }))}
        columns={2}
      />
      <FieldSet>
        <FieldLegend>{t("screenCare")}</FieldLegend>
        <FieldGroup>
          <SwitchField name="low_power" label={t("lowPower")} description={t("lowPowerDescription")} />
          <SwitchField name="pixel_shift" label={t("pixelShift")} description={t("pixelShiftDescription")} />
          <AlertFields />
          <SwitchField name="dim" label={t("dim")} description={t("dimDescription")} />
          {dim && (
            <div className="grid gap-4 sm:grid-cols-2">
              <TextInputField type="time" name="dim_start" label={t("dimStart")} />
              <TextInputField type="time" name="dim_end" label={t("dimEnd")} />
              <div className="sm:col-span-2">
                <SelectField name="dim_time_zone" label={t("timeZone")} options={zones.map((z) => ({ value: z, label: z }))} />
              </div>
            </div>
          )}
        </FieldGroup>
      </FieldSet>
    </div>
  );
}

// Every time zone the browser knows, with the form's own first when the
// browser doesn't know it.
function useTimeZones(): string[] {
  const current = useWatch({ name: "dim_time_zone" }) as string;
  const all = useMemo(() => (typeof Intl.supportedValuesOf === "function" ? Intl.supportedValuesOf("timeZone") : ["UTC"]), []);
  return current === "" || all.includes(current) ? all : [current, ...all];
}
