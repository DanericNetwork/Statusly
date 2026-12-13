import { useEffect, useEffectEvent, useRef, useState } from "react";

import { retryDelay } from "@/hooks/use-live-events";
import { pushHistory } from "@/lib/screen-layout";
import {
  applyEvent,
  isPrivate,
  readScreen,
  screenEventsUrl,
  type AnyScreen,
  type ScreenEvents,
  type ServerSample,
  type ScreenSource,
} from "@/lib/screens";

// The event names a screen applies to its data.
const APPLIED = ["monitor", "server", "check", "server_sample"] as const satisfies readonly (keyof ScreenEvents)[];

// A low-power screen reads its data this often instead of streaming.
export const POLL_MS = 30_000;
// A stream that sent nothing for this long, pings included (every 25 s),
// is taken for dead: a connection can die without the browser noticing.
export const SILENT_MS = 60_000;
// How often a streaming screen checks that its stream is alive.
const WATCH_MS = 15_000;
// A streaming screen reads its data again this often all the same: the
// next occurrence of a maintenance window shows only in the data.
export const RESYNC_MS = 10 * 60_000;
// Server events read the data again at most this often: a wall of many
// servers hears a sample every few seconds.
export const SERVER_READ_MS = 10_000;

// The newest sample of each server that has one, by key. A low-power
// screen draws no trend, so it keeps none.
function samplesOf(screen: AnyScreen): [number, ServerSample][] {
  if (!isPrivate(screen) || screen.display.low_power) return [];
  return screen.servers.flatMap((s): [number, ServerSample][] => (s.latest ? [[s.key, s.latest]] : []));
}

type History = ReadonlyMap<number, readonly number[]>;
const NO_HISTORY: History = new Map();

// Adds a value to the history of key on screen i.
function pushAt(histories: readonly History[], i: number, key: number, value: number): History[] {
  const next = [...histories];
  for (let j = 0; j <= i; j++) next[j] ??= NO_HISTORY;
  next[i] = pushHistory(next[i], key, value);
  return next;
}

// The CPU history of screens from their newest samples.
function initialCpu(screens: readonly AnyScreen[]): History[] {
  return screens.map((screen) => samplesOf(screen).reduce((h, [key, sample]) => pushHistory(h, key, sample.cpu_percent), NO_HISTORY));
}

export type ScreenState = {
  // The display's data: what the server rendered, then what the stream
  // and the reads after it brought.
  screen: AnyScreen;
  // The display or the link is gone: deleted, made private, or the token
  // revoked. The screen stops reading.
  gone: boolean;
  // The stream is open, or (low-power) the last read worked.
  live: boolean;
  // When the data was last known to be current (ms): the last read, or
  // the stream's last event. The screen marks itself stale from it.
  checkedAt: number;
  // The newest response times of each monitor by key, oldest first, from
  // the stream's check results (token displays). Bounded.
  latencies: History;
  // Each server's recent CPU use, by key (token displays).
  cpuHistory: History;
};

export type ScreenOptions = {
  // Loads the page again; called when the backend's version changed, as
  // after a deploy. Defaults to a reload.
  onNewVersion?: () => void;
};

// What a live screen reads and streams: one display, or a rotation of
// several (data T), which one stream serves.
export type Feed<T> = {
  // Names what is read: a new key starts over.
  key: string;
  // Reads the data with the backend's version: null when it is gone
  // (404), or an error to retry.
  read: (signal: AbortSignal) => Promise<{ data: T; version: string } | null>;
  eventsUrl: string;
  // The displays' data in data, in order. The stream's events name one by
  // its place, "screen", 0 when left out.
  screens: (data: T) => readonly AnyScreen[];
  withScreens: (data: T, screens: AnyScreen[]) => T;
  // Changes with every change of what data shows; hello names it.
  stamp: (data: T) => string;
  // Reads every POLL_MS instead of streaming.
  lowPower: (data: T) => boolean;
};

export type LiveScreens<T> = {
  data: T;
  gone: boolean;
  live: boolean;
  checkedAt: number;
  // By screen, as in ScreenState; a screen without any may be left out.
  latencies: readonly History[];
  cpuHistory: readonly History[];
};

// Keeps a screen's data current for as long as it runs, which may be weeks.
export function useScreen(source: ScreenSource, initial: AnyScreen, options: ScreenOptions = {}): ScreenState {
  const live = useLiveScreens(displayFeed(source), initial, options);
  return {
    screen: live.data,
    gone: live.gone,
    live: live.live,
    checkedAt: live.checkedAt,
    latencies: live.latencies[0] ?? NO_HISTORY,
    cpuHistory: live.cpuHistory[0] ?? NO_HISTORY,
  };
}

// One display as a feed.
function displayFeed(source: ScreenSource): Feed<AnyScreen> {
  return {
    key: source.kind === "public" ? `p:${source.slug}` : `t:${source.token}`,
    read: async (signal) => {
      const got = await readScreen(source, signal);
      return got && { data: got.screen, version: got.version };
    },
    eventsUrl: screenEventsUrl(source),
    screens: (screen) => [screen],
    withScreens: (_, [screen]) => screen,
    stamp: (screen) => screen.display.updated_at,
    lowPower: (screen) => screen.display.low_power,
  };
}

// Keeps a feed's data current for as long as it runs, which may be weeks.
//
// A screen streams its feed's events, applies them, and reads the data
// again when the stream says the display or its notices changed, when the
// data is older than the display (hello), after the stream was down (it
// carries no history), and every RESYNC_MS. A stream that goes silent is
// closed and opened again. A low-power screen opens no stream and reads
// the data every POLL_MS instead. A rotation's displays share the one
// stream, so showing another one opens nothing.
//
// Failures back off and retry forever; a display that is gone (404) ends
// it. When the backend's version changes the page loads again, so a
// screen runs the code of the latest deploy. Every timer, request and
// stream ends with the effect, and the only state that grows with time,
// the response times and CPU use, is bounded.
export function useLiveScreens<T>(feed: Feed<T>, initial: T, options: ScreenOptions = {}): LiveScreens<T> {
  const [data, setData] = useState(initial);
  const [gone, setGone] = useState(false);
  const [live, setLive] = useState(false);
  const [checkedAt, setCheckedAt] = useState(() => Date.now());
  const [latencies, setLatencies] = useState<readonly History[]>(() => []);
  const [cpuHistory, setCpuHistory] = useState<readonly History[]>(() => initialCpu(feed.screens(initial)));
  // When each server's newest sample in cpuHistory was taken, by
  // "screen:key".
  const sampled = useRef(
    new Map<string, string>(
      feed.screens(initial).flatMap((screen, i) => samplesOf(screen).map(([key, sample]) => [`${i}:${key}`, sample.checked_at] as const)),
    ),
  );
  const current = useRef(initial);
  const version = useRef<string | null>(null);
  const key = feed.key;
  const lowPower = feed.lowPower(data);
  const feedNow = useEffectEvent(() => feed);

  const update = useEffectEvent((next: T) => {
    const f = feedNow();
    // New contents give the keys new meanings: start the history afresh.
    if (f.stamp(next) !== f.stamp(current.current)) {
      setLatencies([]);
      setCpuHistory([]);
      sampled.current.clear();
    }
    f.screens(next).forEach((screen, i) => {
      for (const [key, sample] of samplesOf(screen)) {
        const at = `${i}:${key}`;
        if (sampled.current.get(at) === sample.checked_at) continue;
        sampled.current.set(at, sample.checked_at);
        setCpuHistory((h) => pushAt(h, i, key, sample.cpu_percent));
      }
    });
    current.current = next;
    setData(next);
  });
  const fresh = useEffectEvent(() => setCheckedAt(Date.now()));
  const received = useEffectEvent((name: (typeof APPLIED)[number], data: string) => {
    let event: unknown;
    try {
      event = JSON.parse(data);
    } catch {
      return;
    }
    fresh();
    const f = feedNow();
    const at = (event as { screen?: unknown }).screen ?? 0;
    const screens = [...f.screens(current.current)];
    if (typeof at !== "number" || !screens[at]) return;
    screens[at] = applyEvent(screens[at], name, event as ScreenEvents[typeof name]);
    update(f.withScreens(current.current, screens));
    if (name === "check") {
      const e = event as ScreenEvents["check"];
      if (e.latency_ms !== null && e.status === "up") setLatencies((h) => pushAt(h, at, e.key, e.latency_ms as number));
    }
  });
  // Notes the backend's version; a new one loads the page again.
  const sawVersion = useEffectEvent((v: string | undefined) => {
    if (!v) return;
    if (version.current === null) {
      version.current = v;
    } else if (v !== version.current) {
      version.current = v;
      (options.onNewVersion ?? (() => window.location.reload()))();
    }
  });
  const markGone = useEffectEvent(() => {
    setGone(true);
    setLive(false);
  });

  useEffect(() => {
    let es: EventSource | null = null;
    let retryTimer: number | undefined;
    let pollTimer: number | undefined;
    let watchTimer: number | undefined;
    let resyncTimer: number | undefined;
    let attempt = 0;
    let opens = 0;
    let lastEvent = Date.now();
    let stopped = false;
    // One read at a time: a read asked for meanwhile runs after it.
    let reading: Promise<boolean> | null = null;
    let again = false;
    // Whether the last read worked, for a low-power screen's live mark.
    let readOk = false;
    const aborts = new Set<AbortController>();

    // Reads the data once; false when the display is gone or the screen
    // stopped. A failed read keeps what shows and counts as still there.
    const readOnce = async (): Promise<boolean> => {
      const abort = new AbortController();
      aborts.add(abort);
      let got: { data: T; version: string } | null;
      try {
        got = await feedNow().read(abort.signal);
      } catch {
        readOk = false;
        return !stopped;
      } finally {
        aborts.delete(abort);
      }
      if (stopped) return false;
      if (got === null) {
        stopped = true;
        markGone();
        return false;
      }
      readOk = true;
      fresh();
      update(got.data);
      sawVersion(got.version);
      return true;
    };

    const reload = (): Promise<boolean> => {
      if (reading) {
        again = true;
        return reading;
      }
      reading = (async () => {
        let alive = await readOnce();
        while (alive && again) {
          again = false;
          alive = await readOnce();
        }
        again = false;
        reading = null;
        return alive;
      })();
      return reading;
    };

    // Reads the data again for what a server event doesn't carry, such as
    // its metrics and when it was last seen.
    let lastServerRead = 0;
    let serverTimer: number | undefined;
    const readServers = () => {
      if (serverTimer !== undefined) return;
      serverTimer = window.setTimeout(
        () => {
          serverTimer = undefined;
          lastServerRead = Date.now();
          void reload();
        },
        Math.max(0, lastServerRead + SERVER_READ_MS - Date.now()),
      );
    };

    const close = () => {
      if (!es) return;
      es.close();
      es = null;
      setLive(false);
    };

    const retry = () => {
      if (stopped) return;
      window.clearTimeout(retryTimer);
      retryTimer = window.setTimeout(connect, retryDelay(attempt));
      attempt += 1;
    };

    // A stream that failed or went silent: find out whether the display
    // is still there, then open a new one after a back-off.
    const lost = () => {
      close();
      void reload().then((alive) => {
        if (alive) retry();
      });
    };

    function connect() {
      if (stopped) return;
      close();
      const stream = new EventSource(feedNow().eventsUrl);
      es = stream;
      lastEvent = Date.now();
      const heard = () => {
        lastEvent = Date.now();
      };
      stream.addEventListener("hello", (e) => {
        heard();
        attempt = 0;
        setLive(true);
        fresh();
        let hello: ScreenEvents["hello"] | null = null;
        try {
          hello = JSON.parse((e as MessageEvent<string>).data) as ScreenEvents["hello"];
        } catch {
          // Read the data again below.
        }
        sawVersion(hello?.version);
        const stale = hello === null || hello.updated_at !== feedNow().stamp(current.current);
        if (opens > 0 || stale) void reload();
        opens += 1;
      });
      stream.addEventListener("ping", () => {
        heard();
        fresh();
      });
      for (const name of APPLIED) {
        stream.addEventListener(name, (e) => {
          heard();
          received(name, (e as MessageEvent<string>).data);
          if (name === "server" || name === "server_sample") readServers();
        });
      }
      stream.addEventListener("notices", () => {
        heard();
        void reload();
      });
      stream.addEventListener("changed", () => {
        close();
        void reload().then((alive) => {
          if (alive) connect();
        });
      });
      // An error answer (such as 404 for a revoked token, or 429) or a
      // dropped connection.
      stream.onerror = () => {
        if (es === stream) lost();
      };
    }

    if (lowPower) {
      const poll = () => {
        void reload().then((alive) => {
          setLive(alive && readOk);
          if (alive) pollTimer = window.setTimeout(poll, POLL_MS);
        });
      };
      pollTimer = window.setTimeout(poll, 0);
    } else {
      connect();
      watchTimer = window.setInterval(() => {
        if (es && Date.now() - lastEvent > SILENT_MS) lost();
      }, WATCH_MS);
      resyncTimer = window.setInterval(() => {
        if (es) void reload();
      }, RESYNC_MS);
    }

    return () => {
      stopped = true;
      window.clearTimeout(retryTimer);
      window.clearTimeout(pollTimer);
      window.clearTimeout(serverTimer);
      window.clearInterval(watchTimer);
      window.clearInterval(resyncTimer);
      for (const abort of aborts) abort.abort();
      es?.close();
      es = null;
    };
  }, [key, lowPower]);

  return { data, gone, live, checkedAt, latencies, cpuHistory };
}
