import { useEffect, useEffectEvent } from "react";

import type { AgentStatus } from "@/lib/agents";

// Live updates from GET /api/events (Server-Sent Events). Each event is named
// after the backend's NOTIFY channel, and its data is that channel's payload.

export type CheckResultEvent = {
  monitor_id: number;
  location: string;
  checked_at: string;
  status: "up" | "down";
  // Null when the check measured none, such as a push without a ping.
  latency_ms: number | null;
  message: string;
  // Checked during a maintenance window: left out of uptime and rollups.
  maintenance: boolean;
  // The monitor as a whole counted as down by its confirmation rule at this
  // check. Uptime counts this, not the location's own status.
  monitor_down: boolean;
};

export type MonitorStateEvent = {
  monitor_id: number;
  from: string;
  to: string;
  at: string;
  message: string;
};

// A send of a notification ended: sent, failed and due again (retrying), or
// given up on (failed). monitor_id is null for a monitor deleted since.
export type NotificationResultEvent = {
  id: number;
  monitor_id: number | null;
  channel_id: number;
  status: "sent" | "retrying" | "failed";
};

// An agent went offline (it missed three polls) or came back online. Its
// monitors' own changes come as monitor_state events.
export type AgentStateEvent = {
  agent_id: number;
  name: string;
  from: AgentStatus;
  to: AgentStatus;
  at: string;
};

export type LiveEvents = {
  check_result: CheckResultEvent;
  monitor_state: MonitorStateEvent;
  notification_result: NotificationResultEvent;
  agent_state: AgentStateEvent;
};

export type LiveEventHandlers = {
  [K in keyof LiveEvents]?: (event: LiveEvents[K]) => void;
} & {
  // Called each time the stream opens, the first time included. The stream
  // carries no history, so read the current state here: events sent while
  // the stream was down are not sent again.
  onOpen?: () => void;
};

const EVENT_NAMES = [
  "check_result",
  "monitor_state",
  "notification_result",
  "agent_state",
] as const satisfies readonly (keyof LiveEvents)[];

const RETRY_BASE_MS = 1_000;
const RETRY_MAX_MS = 30_000;

// The wait before reconnect attempt + 1: from 1 s, doubling up to 30 s. A
// random half of it is jitter, so the tabs that lost the stream in the same
// deploy don't all come back at once.
export function retryDelay(attempt: number, random: () => number = Math.random): number {
  const ceiling = Math.min(RETRY_MAX_MS, RETRY_BASE_MS * 2 ** attempt);
  return ceiling / 2 + random() * (ceiling / 2);
}

// Opens the event stream while the component is mounted and hands each event
// to its handler. Handlers may change on every render without reconnecting.
export function useLiveEvents(handlers: LiveEventHandlers): void {
  const opened = useEffectEvent(() => handlers.onOpen?.());
  const received = useEffectEvent((name: keyof LiveEvents, data: string) => {
    const handler = handlers[name] as ((event: unknown) => void) | undefined;
    if (!handler) return;
    let event: unknown;
    try {
      event = JSON.parse(data);
    } catch {
      return;
    }
    handler(event);
  });

  useEffect(() => {
    let source: EventSource | null = null;
    let timer: number | undefined;
    let attempt = 0;

    const connect = () => {
      const es = new EventSource("/api/events");
      source = es;
      es.onopen = () => {
        attempt = 0;
        opened();
      };
      // EventSource reconnects by itself after a dropped connection, but
      // without backing off, and gives up for good after an error answer
      // such as 401 or 503. Reconnecting here covers both.
      es.onerror = () => {
        es.close();
        source = null;
        timer = window.setTimeout(connect, retryDelay(attempt));
        attempt += 1;
      };
      for (const name of EVENT_NAMES) {
        es.addEventListener(name, (e) => received(name, (e as MessageEvent<string>).data));
      }
    };

    connect();
    return () => {
      window.clearTimeout(timer);
      source?.close();
    };
  }, []);
}
