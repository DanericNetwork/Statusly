import { useEffect, useEffectEvent, useRef, useState } from "react";

import { retryDelay } from "@/hooks/use-live-events";
import { applyEvent, readScreen, screenEventsUrl, type AnyScreen, type ScreenEvents, type ScreenSource } from "@/lib/screens";

// The event names a screen applies, besides hello and changed.
const APPLIED = ["monitor", "server", "check", "server_sample"] as const satisfies readonly (keyof ScreenEvents)[];

export type ScreenState = {
  // The display's data, newest first: what the server rendered, then what
  // the stream and the reads after it brought.
  screen: AnyScreen;
  // The display or the link is gone: deleted, made private, or the token
  // revoked. The screen stops reading.
  gone: boolean;
  // The stream is open, so what shows is current.
  live: boolean;
};

// Keeps a screen's data current: opens the display's stream while mounted,
// applies its events, and reads the data again when the stream says the
// display changed, when the data is older than the display (hello), and
// after the stream was down, as it carries no history. A display that is
// gone (404) ends it. There is no session involved, so nothing here ever
// sends the screen to sign in.
export function useScreen(source: ScreenSource, initial: AnyScreen): ScreenState {
  const [screen, setScreen] = useState(initial);
  const [gone, setGone] = useState(false);
  const [live, setLive] = useState(false);
  const current = useRef(initial);
  const key = source.kind === "public" ? `p:${source.slug}` : `t:${source.token}`;

  const update = useEffectEvent((next: AnyScreen) => {
    current.current = next;
    setScreen(next);
  });
  const received = useEffectEvent((name: (typeof APPLIED)[number], data: string) => {
    let event: unknown;
    try {
      event = JSON.parse(data);
    } catch {
      return;
    }
    update(applyEvent(current.current, name, event as ScreenEvents[typeof name]));
  });
  const markGone = useEffectEvent(() => {
    setGone(true);
    setLive(false);
  });
  const sourceNow = useEffectEvent(() => source);

  useEffect(() => {
    let es: EventSource | null = null;
    let timer: number | undefined;
    let attempt = 0;
    let opens = 0;
    let stopped = false;

    // Reads the data again; false when the display is gone. A failed read
    // keeps what shows and counts as still there.
    const reload = async (): Promise<boolean> => {
      try {
        const next = await readScreen(sourceNow());
        if (stopped) return false;
        if (next === null) {
          stopped = true;
          markGone();
          return false;
        }
        update(next);
      } catch {
        // Kept; the next try reads it.
      }
      return !stopped;
    };

    const retry = () => {
      if (stopped) return;
      timer = window.setTimeout(connect, retryDelay(attempt));
      attempt += 1;
    };

    const close = () => {
      es?.close();
      es = null;
      setLive(false);
    };

    function connect() {
      if (stopped) return;
      const source = new EventSource(screenEventsUrl(sourceNow()));
      es = source;
      source.addEventListener("hello", (e) => {
        attempt = 0;
        setLive(true);
        let hello: ScreenEvents["hello"] | null = null;
        try {
          hello = JSON.parse((e as MessageEvent<string>).data) as ScreenEvents["hello"];
        } catch {
          // Read the data again below.
        }
        const stale = hello === null || hello.updated_at !== current.current.display.updated_at;
        if (opens > 0 || stale) void reload();
        opens += 1;
      });
      for (const name of APPLIED) {
        source.addEventListener(name, (e) => received(name, (e as MessageEvent<string>).data));
      }
      source.addEventListener("changed", () => {
        close();
        void reload().then((alive) => {
          if (alive) connect();
        });
      });
      // An error answer (such as 404 for a revoked token, or 429) or a
      // dropped connection: find out whether the display is still there,
      // then try again with a back-off.
      source.onerror = () => {
        close();
        void reload().then((alive) => {
          if (alive) retry();
        });
      };
    }

    connect();
    return () => {
      stopped = true;
      window.clearTimeout(timer);
      es?.close();
    };
  }, [key]);

  return { screen, gone, live };
}
