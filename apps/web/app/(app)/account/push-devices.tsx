"use client";

import { BellRingIcon, MonitorSmartphoneIcon, Trash2Icon } from "lucide-react";
import { useFormatter, useTranslations } from "next-intl";
import { useCallback, useEffect, useState } from "react";
import { toast } from "sonner";

import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { deviceName, deviceSubscription, pushApi, pushSupport, subscribeDevice, type PushDevice } from "@/lib/push";

type Devices = { kind: "loading" } | { kind: "failed" } | { kind: "ready"; devices: PushDevice[] };

// The account page's push card: turns push notifications on or off for
// this browser, and lists every device of the user that gets them. Which
// alerts arrive is up to the notification channels of type "webpush".
export function PushDevices() {
  const t = useTranslations("PushDevices");
  const format = useFormatter();
  // The app shell renders its pages in the browser only, so these can be
  // read at once.
  const [support] = useState(pushSupport);
  const [permission, setPermission] = useState<NotificationPermission | null>(() =>
    support === "supported" ? Notification.permission : null,
  );
  // This browser's push subscription, which a device in the list matches.
  const [endpoint, setEndpoint] = useState<string | null>(null);
  const [devices, setDevices] = useState<Devices>({ kind: "loading" });
  const [busy, setBusy] = useState(false);

  const load = useCallback(() => {
    pushApi.list().then(
      (list) => setDevices({ kind: "ready", devices: list }),
      () => setDevices({ kind: "failed" }),
    );
  }, []);

  useEffect(load, [load]);

  useEffect(() => {
    if (support !== "supported") return;
    let live = true;
    deviceSubscription().then(
      (subscription) => live && setEndpoint(subscription?.endpoint ?? null),
      () => {}, // as if not subscribed
    );
    return () => {
      live = false;
    };
  }, [support]);

  const list = devices.kind === "ready" ? devices.devices : [];
  const thisDevice = endpoint ? list.find((device) => device.endpoint === endpoint) : undefined;

  function label(device: PushDevice) {
    const name = deviceName(device.user_agent);
    return name ? t("deviceName", name) : device.user_agent || t("unknownDevice");
  }

  async function enable() {
    setBusy(true);
    try {
      // Asked first, while the click still counts: browsers only show the
      // question in answer to one.
      const answer = await Notification.requestPermission();
      setPermission(answer);
      if (answer !== "granted") return;
      const device = await subscribeDevice();
      setEndpoint(device.endpoint);
      toast.success(t("on"));
      load();
    } catch {
      toast.error(t("enableFailed"));
    } finally {
      setBusy(false);
    }
  }

  // Removes a device; for this one, also ends the browser's subscription.
  async function remove(device: PushDevice) {
    const here = device.endpoint === endpoint;
    setBusy(true);
    try {
      await pushApi.remove(device.id);
    } catch {
      toast.error(t(here ? "disableFailed" : "removeFailed"));
      return;
    } finally {
      setBusy(false);
    }
    setDevices((s) => (s.kind === "ready" ? { kind: "ready", devices: s.devices.filter((d) => d.id !== device.id) } : s));
    toast.success(here ? t("disabled") : t("removed", { device: label(device) }));
    if (!here) return;
    setEndpoint(null);
    // The server sends nothing to it anymore, so a failure here is harmless.
    deviceSubscription()
      .then((subscription) => subscription?.unsubscribe())
      .catch(() => {});
  }

  function status() {
    if (support === "ios-not-installed") return <p className="text-sm">{t("iosNotInstalled")}</p>;
    if (support === "unsupported") return <p className="text-sm">{t("unsupported")}</p>;
    if (permission === "denied") return <p className="text-sm">{t("denied")}</p>;
    if (devices.kind === "loading") return <Skeleton className="h-8 w-56" />;
    if (thisDevice) {
      return (
        <div className="flex flex-wrap items-center justify-between gap-3">
          <p className="text-sm">{t("on")}</p>
          <Button variant="outline" disabled={busy} onClick={() => void remove(thisDevice)}>
            {t("disable")}
          </Button>
        </div>
      );
    }
    return (
      <Button className="self-start" disabled={busy} onClick={() => void enable()}>
        <BellRingIcon />
        {t("enable")}
      </Button>
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t("title")}</CardTitle>
        <CardDescription>{t("description")}</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-6">
        <div className="flex flex-col gap-3">
          {support !== "ios-not-installed" && <p className="text-sm text-muted-foreground">{t("iosNote")}</p>}
          {status()}
        </div>
        <section className="flex flex-col gap-2" aria-labelledby="push-devices-title">
          <h3 id="push-devices-title" className="text-sm font-medium">
            {t("devices")}
          </h3>
          {devices.kind === "loading" && <Skeleton className="h-12 w-full" />}
          {devices.kind === "failed" && <p className="text-sm text-muted-foreground">{t("devicesFailed")}</p>}
          {devices.kind === "ready" && list.length === 0 && <p className="text-sm text-muted-foreground">{t("noDevices")}</p>}
          {list.length > 0 && (
            <ul className="divide-y">
              {list.map((device) => {
                const name = label(device);
                return (
                  <li key={device.id} className="flex items-center gap-3 py-2">
                    <MonitorSmartphoneIcon className="size-4 shrink-0 text-muted-foreground" aria-hidden />
                    <div className="flex min-w-0 flex-1 flex-col">
                      <div className="flex min-w-0 items-center gap-2">
                        <span className="truncate text-sm" title={device.user_agent}>
                          {name}
                        </span>
                        {device === thisDevice && <Badge variant="secondary">{t("thisDevice")}</Badge>}
                      </div>
                      <span className="text-xs text-muted-foreground">
                        {t("added", { date: format.dateTime(new Date(device.created_at), { dateStyle: "medium" }) })}
                      </span>
                    </div>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      disabled={busy}
                      aria-label={t("remove", { device: name })}
                      onClick={() => void remove(device)}
                    >
                      <Trash2Icon />
                    </Button>
                  </li>
                );
              })}
            </ul>
          )}
        </section>
      </CardContent>
    </Card>
  );
}
