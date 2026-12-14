"use client";

import { CircleAlertIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useEffect, useRef, useState } from "react";

import { downOf, loadAlerted, nextAlert, saveAlerted, type Alerted, type Down } from "@/lib/screen-alert";
import type { AnyScreen } from "@/lib/screens";

// How long each alert stays before the screen settles into its template.
export const ALERT_MS = { pulse: 10_000, banner: 8_000 };
// How often a repeat is looked for.
const CHECK_MS = 5_000;
// The banner names this many; the screen under it shows them all.
const NAMED = 5;

// The alert over a screen: a red pulse around its edge, or a banner over
// all of it, for a few seconds when something goes down. screens are all
// the page shows (all of a rotation's, not only the one on screen), and
// memory names the page in the browser's storage. Recovery clears it.
export function ScreenAlert({ screens, memory }: { screens: readonly AnyScreen[]; memory: string }) {
  const down = downOf(screens);
  // The effect runs when what is down changes, not on every update.
  const signature = JSON.stringify(down);
  const alerted = useRef<{ memory: string; value: Alerted | null }>(undefined);
  const [playing, setPlaying] = useState<{ ids: string[]; run: number } | null>(null);

  useEffect(() => {
    const check = () => {
      if (alerted.current?.memory !== memory) alerted.current = { memory, value: loadAlerted(memory) };
      const next = nextAlert(alerted.current.value, JSON.parse(signature) as Down[], Date.now());
      alerted.current.value = next.alerted;
      saveAlerted(memory, next.alerted);
      if (next.play.length === 0) return;
      setPlaying((p) => ({ ids: [...new Set([...(p?.ids ?? []), ...next.play.map((d) => d.id)])], run: (p?.run ?? 0) + 1 }));
    };
    const first = window.setTimeout(check, 0);
    const repeat = window.setInterval(check, CHECK_MS);
    return () => {
      window.clearTimeout(first);
      window.clearInterval(repeat);
    };
  }, [memory, signature]);

  const shown = playing ? down.filter((d) => d.alert !== "off" && playing.ids.includes(d.id)) : [];
  const style = shown.some((d) => d.alert === "banner") ? "banner" : "pulse";
  const run = playing?.run;

  // A new problem while one plays starts the time again.
  useEffect(() => {
    if (run === undefined) return;
    const timer = window.setTimeout(() => setPlaying(null), ALERT_MS[style]);
    return () => window.clearTimeout(timer);
  }, [run, style]);

  if (shown.length === 0) return null;
  return style === "banner" ? <Banner down={shown} /> : <Pulse down={shown} still={shown.some((d) => d.lowPower)} />;
}

function useName() {
  const t = useTranslations("Screen");
  return (d: Down) => t(d.kind === "server" ? "alertServer" : "alertMonitor", { name: d.name });
}

// A red edge that pulses. It holds still on a low-power display and for
// those who ask for less motion (globals.css).
function Pulse({ down, still }: { down: Down[]; still: boolean }) {
  const name = useName();
  return (
    <div role="alert" className="screen-alert-pulse pointer-events-none fixed inset-0 z-50" data-testid="screen-alert-pulse" data-still={still || undefined}>
      <span className="sr-only">{down.map(name).join(", ")}</span>
    </div>
  );
}

function Banner({ down }: { down: Down[] }) {
  const t = useTranslations("Screen");
  const name = useName();
  return (
    <div
      role="alert"
      className="fixed inset-0 z-50 flex flex-col items-center justify-center gap-[0.6em] bg-destructive p-[2em] text-center text-white"
      data-testid="screen-alert-banner"
    >
      <CircleAlertIcon className="size-[8em] shrink-0" aria-hidden />
      <ul className="flex max-w-full flex-col gap-[0.2em] text-[3.5em] leading-tight font-semibold">
        {down.slice(0, NAMED).map((d) => (
          <li key={d.id} className="truncate">
            {name(d)}
          </li>
        ))}
      </ul>
      {down.length > NAMED && <p className="text-[2em]">{t("alertMore", { count: down.length - NAMED })}</p>}
    </div>
  );
}
