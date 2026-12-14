"use client";

import { LayersIcon, PauseIcon } from "lucide-react";
import { useTranslations } from "next-intl";
import { useEffect, useState } from "react";

import { useLiveScreens, type Feed, type ScreenOptions } from "@/hooks/use-screen";
import {
  hasProblem,
  readRotation,
  rotationEventsUrl,
  shownIndex,
  type RotationScreenData,
  type RotationSource,
} from "@/lib/rotations";
import type { AnyScreen } from "@/lib/screens";

import { DisplayView, Gone, ScreenMessage, ScreenRoot } from "./display-screen";
import { ScreenAlert } from "./screen-alert";

const NO_HISTORY: ReadonlyMap<number, readonly number[]> = new Map();

// A rotation as a feed: all of its displays' data, kept current by one
// stream.
function rotationFeed(source: RotationSource): Feed<RotationScreenData> {
  return {
    key: source.kind === "public" ? `rp:${source.slug}` : `rt:${source.token}`,
    read: (signal) => readRotation(source, signal),
    eventsUrl: rotationEventsUrl(source),
    screens: (data) => data.screens.map((s) => s.screen),
    withScreens: (data, screens: AnyScreen[]) => ({
      ...data,
      screens: data.screens.map((s, i) => ({ ...s, screen: screens[i] ?? s.screen })),
    }),
    stamp: (data) => data.rotation.updated_at,
    lowPower: () => false,
  };
}

// A rotation as a screen shows it: its displays in turn, each for its own
// seconds, for weeks on end. All of them stay current all the time, from
// one stream, so switching is only drawing another one: nothing reads or
// reconnects. With stop on problem, a display that shows a problem holds
// the screen until it is resolved; then the rotation goes on from there.
export function RotationScreen({
  source,
  initial,
  options,
}: {
  source: RotationSource;
  initial: RotationScreenData;
  options?: ScreenOptions;
}) {
  const t = useTranslations("Screen");
  const { data, gone, live, checkedAt, latencies, cpuHistory } = useLiveScreens(rotationFeed(source), initial, options);
  const screens = data.screens;
  const count = screens.length;
  const [index, setIndex] = useState(0);
  const at = count === 0 ? 0 : Math.min(index, count - 1);
  const stop = data.rotation.stop_on_problem;
  const problems = screens.map((s) => hasProblem(s.screen));
  const shown = shownIndex(problems, at, stop);
  const held = stop && problems[shown] === true;
  // A problem moved the rotation: it goes on from there once resolved.
  if (shown !== index && count > 0) setIndex(shown);

  const seconds = screens[shown]?.seconds ?? 0;
  useEffect(() => {
    if (held || count < 2 || seconds <= 0) return;
    const timer = window.setTimeout(() => setIndex((shown + 1) % count), seconds * 1000);
    return () => window.clearTimeout(timer);
  }, [held, count, shown, seconds]);

  const current = screens[shown]?.screen;
  const theme = current?.display.theme ?? "dark";

  if (gone) {
    return (
      <ScreenRoot theme={theme}>
        <Gone />
      </ScreenRoot>
    );
  }
  if (!current) {
    return (
      <ScreenRoot theme={theme}>
        <ScreenMessage Icon={LayersIcon} title={data.rotation.name} description={t("rotationEmpty")} />
      </ScreenRoot>
    );
  }

  const note =
    count > 1 ? (
      <span className="flex items-center gap-[0.4em] tabular-nums" data-testid="rotation-place" data-held={held || undefined}>
        {held && <PauseIcon className="size-[1em]" aria-hidden />}
        {held ? t("rotationHeld", { at: shown + 1, count }) : t("rotationAt", { at: shown + 1, count })}
      </span>
    ) : undefined;

  return (
    <ScreenRoot theme={theme}>
      <DisplayView
        screen={current}
        live={live}
        checkedAt={checkedAt}
        latencies={latencies[shown] ?? NO_HISTORY}
        cpuHistory={cpuHistory[shown] ?? NO_HISTORY}
        note={note}
      />
      <ScreenAlert screens={screens.map((s) => s.screen)} memory={`rotation.${data.rotation.slug}`} />
    </ScreenRoot>
  );
}
