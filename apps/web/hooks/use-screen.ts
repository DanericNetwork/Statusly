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
  type ScreenRead,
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
  latencies: ReadonlyMap<number, readonly number[]>;
  // Each server's recent CPU use, by key (token displays).
  cpuHistory: ReadonlyMap<number, readonly number[]>;
};

export type ScreenOptions = {
  // Loads the page again; called when the backend's version changed, as
  // after a deploy. Defaults to a reload.
  onNewVersion?: () => void;
};

// Keeps a screen's data current for as long as it runs, which may be weeks.
//
// A screen streams its display's events, applies them, and reads the data
// again when the stream says the display or its notices changed, when the
// data is older than the display (hello), after the stream was down (it
// carries no history), and every RESYNC_MS. A stream that goes silent is
// closed and opened again. A low-power screen opens no stream and reads
// the data every POLL_MS instead.
//
// Failures back off and retry forever; a display that is gone (404) ends
// it. When the backend's version changes the page loads again, so a
// screen runs the code of the latest deploy. Every timer, request and
// stream ends with the effect, and the only state that grows with time,
// the response times and CPU use, is bounded.
export function useScreen(source: ScreenSource, initial: AnyScreen, options: ScreenOptions = {}): ScreenState {
  const [screen, setScreen] = useState(initial);
  const [gone, setGone] = useState(false);
  const [live, setLive] = useState(false);
  const [checkedAt, setCheckedAt] = useState(() => Date.now());
  const [latencies, setLatencies] = useState<ReadonlyMap<number, readonly number[]>>(() => new Map());
  const [cpuHistory, setCpuHistory] = useState<ReadonlyMap<number, readonly number[]>>(() =>
    samplesOf(initial).reduce((h, [key, sample]) => pushHistory(h, key, sample.cpu_percent), new Map()),
  );
  // When each server's newest sample in cpuHistory was taken.
  const sampled = useRef(new Map(samplesOf(initial).map(([key, sample]) => [key, sample.checked_at])));
  const current = useRef(initial);
  const version = useRef<string | null>(null);
  const key = source.kind === "public" ? `p:${source.slug}` : `t:${source.token}`;
  const lowPower = screen.display.low_power;

  const update = useEffectEvent((next: AnyScreen) => {
    // New contents give the keys new meanings: start the history afresh.
    if (next.display.updated_at !== current.current.display.updated_at) {
      setLatencies(new Map());
      setCpuHistory(new Map());
      sampled.current.clear();
    }
    for (const [key, sample] of samplesOf(next)) {
      if (sampled.current.get(key) === sample.checked_at) continue;
      sampled.current.set(key, sample.checked_at);
      setCpuHistory((h) => pushHistory(h, key, sample.cpu_percent));
    }
    current.current = next;
    setScreen(next);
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
    update(applyEvent(current.current, name, event as ScreenEvents[typeof name]));
    if (name === "check") {
      const e = event as ScreenEvents["check"];
      if (e.latency_ms !== null && e.status === "up") setLatencies((h) => pushHistory(h, e.key, e.latency_ms as number));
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
  const sourceNow = useEffectEvent(() => source);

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
      let got: ScreenRead | null;
      try {
        got = await readScreen(sourceNow(), abort.signal);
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
      update(got.screen);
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
      const stream = new EventSource(screenEventsUrl(sourceNow()));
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
        const stale = hello === null || hello.updated_at !== current.current.display.updated_at;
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

  return { screen, gone, live, checkedAt, latencies, cpuHistory };
}
