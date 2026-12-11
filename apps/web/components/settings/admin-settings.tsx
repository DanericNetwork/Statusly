"use client";

import { useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { useSession } from "@/components/app-shell/session-context";
import { StatusDot, useStatusText, useStepLabel } from "@/components/setup/step-status";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { getSettings, runTest, saveTab, type Tab } from "@/lib/admin-settings";
import { STEP_SITE } from "@/lib/setup";

import { SettingsForm } from "./settings-form";

type State = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; tabs: Tab[] };

// The admin settings page: the setup wizard's settings, one tab per wizard
// step, with the same forms. Every save comes back with the tab as stored,
// so the form starts over with the new values, sources and masks.
export function AdminSettings() {
  const t = useTranslations("Settings");
  const label = useStepLabel();
  const statusText = useStatusText();
  const { setSiteName } = useSession();
  const [state, setState] = useState<State>({ kind: "loading" });
  const [active, setActive] = useState<string>(STEP_SITE);
  // Counts each tab's saves, so a saved tab's form starts over.
  const [saves, setSaves] = useState<Record<string, number>>({});

  const load = useCallback(() => {
    getSettings().then(
      ({ tabs }) => setState({ kind: "ready", tabs }),
      () => setState({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  function retry() {
    setState({ kind: "loading" });
    load();
  }

  if (state.kind === "loading") {
    return (
      <div className="flex flex-col gap-4" aria-busy>
        <Skeleton className="h-8 w-64" />
        <Skeleton className="h-96 w-full max-w-2xl" />
      </div>
    );
  }

  if (state.kind === "failed") {
    return (
      <div className="flex flex-col items-start gap-4">
        <p className="text-muted-foreground">{t("loadFailed")}</p>
        <Button variant="outline" onClick={retry}>
          {t("retry")}
        </Button>
      </div>
    );
  }

  const { tabs } = state;

  async function save(name: string, settings: Parameters<typeof saveTab>[1]) {
    const saved = await saveTab(name, settings);
    setState({ kind: "ready", tabs: tabs.map((tab) => (tab.name === saved.name ? saved : tab)) });
    setSaves((n) => ({ ...n, [saved.name]: (n[saved.name] ?? 0) + 1 }));
    const siteName = saved.settings.find((s) => s.key === "site_name")?.value;
    if (typeof siteName === "string") setSiteName(siteName);
  }

  return (
    <Tabs value={active} onValueChange={setActive} className="max-w-2xl">
      <TabsList aria-label={t("tabsLabel")} className="flex-wrap">
        {tabs.map((tab) => (
          <TabsTrigger key={tab.name} value={tab.name}>
            <StatusDot status={tab.status} />
            <span>{label(tab.name)}</span>
            <span className="sr-only">({statusText({ status: tab.status, skipped: false })})</span>
          </TabsTrigger>
        ))}
      </TabsList>

      {tabs.map((tab) => (
        <TabsContent key={tab.name} value={tab.name}>
          <Card>
            <CardHeader>
              <CardTitle className="text-lg">{label(tab.name)}</CardTitle>
              <TabDescription name={tab.name} />
            </CardHeader>
            <CardContent>
              <SettingsForm
                key={`${tab.name}-${saves[tab.name] ?? 0}`}
                settings={tab.settings}
                save={(settings) => save(tab.name, settings)}
                onSaved={() => toast.success(t("saved"))}
                tests={tab.tests}
                test={runTest}
                showSource
              />
            </CardContent>
          </Card>
        </TabsContent>
      ))}
    </Tabs>
  );
}

function TabDescription({ name }: { name: string }) {
  const t = useTranslations("Settings");
  const descriptions = useTranslations("Settings.tabDescriptions");
  const has = descriptions.has as (key: string) => boolean;
  const translate = descriptions as unknown as (key: string) => string;
  return <CardDescription>{has(name) ? translate(name) : t("integrationDescription")}</CardDescription>;
}
