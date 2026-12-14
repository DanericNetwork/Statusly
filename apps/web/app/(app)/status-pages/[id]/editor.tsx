"use client";

import { zodResolver } from "@hookform/resolvers/zod";
import { ArrowLeftIcon, ExternalLinkIcon, SearchXIcon } from "lucide-react";
import Link from "next/link";
import { useTranslations } from "next-intl";
import { useCallback, useEffect, useId, useState, type Dispatch, type SetStateAction } from "react";
import { Controller, FormProvider, useForm, useWatch } from "react-hook-form";
import { toast } from "sonner";

import { applyFieldErrors, useErrorText } from "@/components/form-field";
import { SwitchField, TextareaField, TextInputField } from "@/components/monitors/fields";
import { AVAILABLE_STYLES } from "@/components/public-status/styles";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldContent,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
  FieldTitle,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ApiError, fieldErrors } from "@/lib/api";
import { monitorSummary, type MonitorSummary } from "@/lib/monitors";
import {
  getStatusPage,
  HISTORY_DAYS,
  publicPath,
  saveLayout,
  statusPageSchema,
  THEMES,
  updateStatusPage,
  valuesFrom,
  type PageGroup,
  type StatusPage,
  type StatusPageValues,
} from "@/lib/status-pages";

import { CustomCssTab } from "./custom-css-tab";
import { CustomHtmlTab } from "./custom-html-tab";
import { ImageField } from "./image-field";
import { LayoutEditor } from "./layout-editor";
import { sameLayout, toLayout, toLayoutInput, type Layout } from "./layout-state";
import { PagePasswords } from "./passwords";
import { Preview } from "./preview";

type Loaded = { page: StatusPage; groups: PageGroup[]; monitors: MonitorSummary[] };
type State = { kind: "loading" } | { kind: "missing" } | { kind: "failed" } | ({ kind: "ready" } & Loaded);

type Tab = "general" | "access" | "appearance" | "html" | "css" | "layout";

// The tab each form field is on, to open the one with a problem.
const FIELD_TABS: Record<keyof StatusPageValues, Tab> = {
  title: "general",
  slug: "general",
  description: "general",
  published: "general",
  noindex: "general",
  password_protected: "access",
  style: "appearance",
  theme: "appearance",
  accent_color: "appearance",
  show_uptime: "appearance",
  show_response_times: "appearance",
  history_days: "appearance",
  header_html: "html",
  footer_html: "html",
  custom_css: "css",
  allow_external_resources: "css",
};
const FIELDS = Object.keys(FIELD_TABS) as (keyof StatusPageValues)[];

// One status page: its settings and layout in tabs, with a live preview of
// the public page next to them. `id` is the route's, unchecked.
export function StatusPageEditor({ id: rawId }: { id: string }) {
  const id = /^[1-9]\d*$/.test(rawId) ? Number(rawId) : null;
  const t = useTranslations("StatusPageEditor");
  const [state, setState] = useState<State>(id === null ? { kind: "missing" } : { kind: "loading" });

  const load = useCallback(() => {
    if (id === null) return;
    Promise.all([getStatusPage(id), monitorSummary()]).then(
      ([{ status_page, groups }, monitors]) => setState({ kind: "ready", page: status_page, groups, monitors }),
      (err: unknown) => setState(err instanceof ApiError && err.status === 404 ? { kind: "missing" } : { kind: "failed" }),
    );
  }, [id]);

  useEffect(load, [load]);

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-6" aria-busy>
        <Skeleton className="h-12 w-72" />
        <div className="grid gap-6 xl:grid-cols-2">
          <Skeleton className="h-96 w-full" />
          <Skeleton className="h-96 w-full" />
        </div>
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
            <Link href="/status-pages">{t("back")}</Link>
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

  return <EditorForm initialPage={state.page} initialGroups={state.groups} monitors={state.monitors} />;
}

function EditorForm({ initialPage, initialGroups, monitors }: { initialPage: StatusPage; initialGroups: PageGroup[]; monitors: MonitorSummary[] }) {
  const t = useTranslations("StatusPageEditor");
  const formId = useId();
  // The page as stored: its images, and whether it is published.
  const [page, setPage] = useState(initialPage);
  const form = useForm<StatusPageValues>({ resolver: zodResolver(statusPageSchema), defaultValues: valuesFrom(initialPage) });
  const values = useWatch({ control: form.control }) as StatusPageValues;
  const [layout, setLayoutState] = useState<Layout>(() => toLayout(initialGroups));
  const [savedLayout, setSavedLayout] = useState(layout);
  const [layoutErrors, setLayoutErrors] = useState<Record<string, string>>({});
  const [tab, setTab] = useState<Tab>("general");
  const [saving, setSaving] = useState(false);
  const byId = new Map(monitors.map((m) => [m.id, m]));
  const layoutChanged = !sameLayout(layout, savedLayout);
  const dirty = form.formState.isDirty || layoutChanged;
  const errorTabs = new Set(Object.keys(form.formState.errors).map((name) => FIELD_TABS[name as keyof StatusPageValues]));
  if (Object.keys(layoutErrors).length > 0) errorTabs.add("layout");

  // A changed layout no longer matches the places the errors name.
  const setLayout: Dispatch<SetStateAction<Layout>> = (change) => {
    setLayoutErrors((e) => (Object.keys(e).length > 0 ? {} : e));
    setLayoutState(change);
  };

  function showFirstError(errors: Partial<Record<string, unknown>>) {
    const first = FIELDS.find((name) => errors[name]);
    if (first) setTab(FIELD_TABS[first]);
  }

  // Saves the settings and the layout, each only when changed. Each is
  // saved on its own, so a problem with one keeps the other. The tab of the
  // first problem opens.
  async function submit(v: StatusPageValues) {
    setSaving(true);
    let settingsFailed = false;
    let layoutFailed = false;
    if (form.formState.isDirty) {
      try {
        const saved = await updateStatusPage(page.id, { ...v, accent_color: v.accent_color.toLowerCase() });
        setPage(saved);
        form.reset(valuesFrom(saved));
      } catch (err) {
        settingsFailed = true;
        if (applyFieldErrors(err, form.setError, FIELDS)) showFirstError(fieldErrors(err));
        else toast.error(t("saveFailed"));
      }
    }
    if (layoutChanged) {
      try {
        const groups = await saveLayout(page.id, toLayoutInput(layout));
        const next = toLayout(
          groups,
          layout.map((g) => g.key),
        );
        setLayoutState(next);
        setSavedLayout(next);
      } catch (err) {
        layoutFailed = true;
        const fields = fieldErrors(err);
        if (Object.keys(fields).length === 0) toast.error(t("saveFailed"));
        else {
          setLayoutErrors(fields);
          if (!settingsFailed) setTab("layout");
        }
      }
    }
    setSaving(false);
    if (!settingsFailed && !layoutFailed) toast.success(t("saved", { title: form.getValues("title") }));
  }

  return (
    <div className="flex flex-col gap-6">
      <div className="flex flex-col gap-4">
        <Button variant="ghost" size="sm" className="-ml-2 self-start" asChild>
          <Link href="/status-pages">
            <ArrowLeftIcon />
            {t("back")}
          </Link>
        </Button>
        <div className="flex flex-wrap items-start justify-between gap-4">
          <div className="flex min-w-0 flex-col gap-1">
            <div className="flex flex-wrap items-center gap-2">
              <h1 className="font-heading text-xl font-medium tracking-tight">{page.title}</h1>
              {page.published ? <Badge>{t("published")}</Badge> : <Badge variant="outline">{t("draft")}</Badge>}
            </div>
            <p className="font-mono text-xs text-muted-foreground">{publicPath(page.slug)}</p>
          </div>
          <div className="flex flex-wrap items-center gap-2">
            {dirty && <span className="text-xs text-muted-foreground">{t("unsaved")}</span>}
            {page.published && (
              <Button variant="outline" asChild>
                <a href={publicPath(page.slug)} target="_blank" rel="noreferrer">
                  <ExternalLinkIcon />
                  {t("open")}
                </a>
              </Button>
            )}
            <Button type="submit" form={formId} disabled={!dirty || saving}>
              {t("save")}
            </Button>
          </div>
        </div>
      </div>

      <div className="grid items-start gap-6 xl:grid-cols-2">
        <FormProvider {...form}>
          <form id={formId} onSubmit={form.handleSubmit(submit, showFirstError)} noValidate className="min-w-0">
            <Tabs value={tab} onValueChange={(v) => setTab(v as Tab)} className="gap-6">
              {/* Six tabs don't fit beside the preview on every screen, so they wrap. */}
              <TabsList className="flex-wrap">
                {(["general", "access", "appearance", "html", "css", "layout"] as const).map((name) => (
                  <TabsTrigger key={name} value={name}>
                    {t(`tabs.${name}`)}
                    {errorTabs.has(name) && (
                      <span className="size-1.5 rounded-full bg-destructive" role="img" aria-label={t("tabHasErrors")} />
                    )}
                  </TabsTrigger>
                ))}
              </TabsList>
              <TabsContent value="general" forceMount className="data-[state=inactive]:hidden">
                <GeneralTab page={page} onPageChange={setPage} slug={values.slug} />
              </TabsContent>
              <TabsContent value="access" forceMount className="data-[state=inactive]:hidden">
                <AccessTab page={page} />
              </TabsContent>
              <TabsContent value="appearance" forceMount className="data-[state=inactive]:hidden">
                <AppearanceTab />
              </TabsContent>
              <TabsContent value="html" forceMount className="data-[state=inactive]:hidden">
                <CustomHtmlTab />
              </TabsContent>
              <TabsContent value="css" forceMount className="data-[state=inactive]:hidden">
                <CustomCssTab />
              </TabsContent>
              <TabsContent value="layout" forceMount className="data-[state=inactive]:hidden">
                <LayoutEditor layout={layout} setLayout={setLayout} monitors={monitors} errors={layoutErrors} />
              </TabsContent>
            </Tabs>
          </form>
        </FormProvider>
        <div className="flex xl:sticky xl:top-20 xl:h-[calc(100svh-7rem)]">
          <Preview values={values} layout={layout} monitors={byId} logoUrl={page.logo?.url ?? null} />
        </div>
      </div>
    </div>
  );
}

function GeneralTab({ page, onPageChange, slug }: { page: StatusPage; onPageChange: (page: StatusPage) => void; slug: string }) {
  const t = useTranslations("StatusPageEditor");

  return (
    <div className="flex flex-col gap-8">
      <FieldGroup>
        <TextInputField name="title" label={t("title")} />
        <TextInputField name="slug" label={t("slug")} description={t("slugDescription", { path: publicPath(slug.trim() || "…") })} />
        <TextareaField name="description" label={t("description")} description={t("descriptionDescription")} prose rows={3} />
      </FieldGroup>
      <FieldSet>
        <FieldLegend>{t("images")}</FieldLegend>
        <FieldGroup>
          <ImageField page={page} kind="logo" label={t("logo")} description={t("logoDescription")} onChange={onPageChange} />
          <ImageField page={page} kind="favicon" label={t("favicon")} description={t("faviconDescription")} onChange={onPageChange} />
        </FieldGroup>
      </FieldSet>
      <FieldSet>
        <FieldLegend>{t("visibility")}</FieldLegend>
        <FieldGroup>
          <SwitchField name="published" label={t("publishedField")} description={t("publishedDescription")} />
          <SwitchField name="noindex" label={t("noindex")} description={t("noindexDescription")} />
        </FieldGroup>
      </FieldSet>
    </div>
  );
}

// Who may open the page: anyone, or (with password protection on) only
// visitors with one of its passwords. The switch is saved with the other
// settings; the passwords save on their own.
function AccessTab({ page }: { page: StatusPage }) {
  const t = useTranslations("StatusPageEditor");

  return (
    <div className="flex flex-col gap-8">
      <FieldGroup>
        <SwitchField name="password_protected" label={t("passwordProtected")} description={t("passwordProtectedDescription")} />
      </FieldGroup>
      <PagePasswords page={page} />
    </div>
  );
}

function AppearanceTab() {
  const t = useTranslations("StatusPageEditor");

  return (
    <div className="flex flex-col gap-8">
      <ChoiceField
        name="style"
        legend={t("style")}
        options={AVAILABLE_STYLES.map((style) => ({
          value: style,
          title: t(`styles.${style}.name`),
          description: t(`styles.${style}.description`),
        }))}
      />
      <ChoiceField
        name="theme"
        legend={t("theme")}
        options={THEMES.map((theme) => ({ value: theme, title: t(`themes.${theme}`) }))}
        columns={3}
      />
      <AccentField />
      <FieldSet>
        <FieldLegend>{t("show")}</FieldLegend>
        <FieldGroup>
          <SwitchField name="show_uptime" label={t("showUptime")} description={t("showUptimeDescription")} />
          <SwitchField name="show_response_times" label={t("showResponseTimes")} description={t("showResponseTimesDescription")} />
        </FieldGroup>
      </FieldSet>
      <ChoiceField
        name="history_days"
        legend={t("historyDays")}
        options={HISTORY_DAYS.map((days) => ({ value: days, title: t("days", { days }) }))}
        columns={3}
      />
    </div>
  );
}

// A form field picked from a few options shown side by side.
function ChoiceField<V extends string | number>({
  name,
  legend,
  options,
  columns = 1,
}: {
  name: "style" | "theme" | "history_days";
  legend: string;
  options: { value: V; title: string; description?: string }[];
  columns?: 1 | 3;
}) {
  const id = useId();

  return (
    <Controller
      name={name}
      render={({ field }) => (
        <FieldSet>
          <FieldLegend variant="label">{legend}</FieldLegend>
          <RadioGroup
            value={String(field.value)}
            onValueChange={(v) => field.onChange(typeof options[0].value === "number" ? Number(v) : v)}
            className={columns === 3 ? "grid-cols-3" : "grid-cols-1"}
          >
            {options.map((o) => (
              <FieldLabel key={o.value} htmlFor={`${id}-${o.value}`}>
                <Field orientation="horizontal">
                  <FieldContent>
                    <FieldTitle>{o.title}</FieldTitle>
                    {o.description && <FieldDescription>{o.description}</FieldDescription>}
                  </FieldContent>
                  <RadioGroupItem value={String(o.value)} id={`${id}-${o.value}`} />
                </Field>
              </FieldLabel>
            ))}
          </RadioGroup>
        </FieldSet>
      )}
    />
  );
}

// The accent colour as #rrggbb, typed or picked; empty for the theme's own.
function AccentField() {
  const t = useTranslations("StatusPageEditor");
  const errorText = useErrorText();
  const id = useId();

  return (
    <Controller
      name="accent_color"
      render={({ field, fieldState }) => {
        const message = errorText(fieldState.error);
        const value = field.value as string;
        return (
          <Field data-invalid={fieldState.invalid || undefined}>
            <FieldLabel htmlFor={id}>{t("accent")}</FieldLabel>
            <div className="flex items-center gap-2">
              <input
                type="color"
                value={/^#[0-9a-fA-F]{6}$/.test(value) ? value.toLowerCase() : "#000000"}
                onChange={(e) => field.onChange(e.target.value)}
                aria-label={t("accentPicker")}
                className="h-9 w-12 shrink-0 cursor-pointer border bg-field p-1"
              />
              <Input
                id={id}
                ref={field.ref}
                name={field.name}
                value={value}
                onChange={field.onChange}
                onBlur={field.onBlur}
                placeholder="#16a34a"
                spellCheck={false}
                autoComplete="off"
                aria-invalid={fieldState.invalid || undefined}
                aria-describedby={`${id}-description${message ? ` ${id}-error` : ""}`}
                className="w-32 font-mono"
              />
              {value !== "" && (
                <Button type="button" variant="ghost" size="sm" onClick={() => field.onChange("")}>
                  {t("accentClear")}
                </Button>
              )}
            </div>
            <FieldDescription id={`${id}-description`}>{t("accentDescription")}</FieldDescription>
            {message && <FieldError id={`${id}-error`}>{message}</FieldError>}
          </Field>
        );
      }}
    />
  );
}
