import { renderHook } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { retryDelay, useLiveEvents } from "./use-live-events";

// A stand-in for the browser's EventSource that the tests drive by hand.
class FakeEventSource extends EventTarget {
  static all: FakeEventSource[] = [];
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;

  constructor(readonly url: string) {
    super();
    FakeEventSource.all.push(this);
  }

  close() {
    this.closed = true;
  }

  open() {
    this.onopen?.();
  }

  fail() {
    this.onerror?.();
  }

  send(name: string, data: string) {
    this.dispatchEvent(new MessageEvent(name, { data }));
  }
}

function latest(): FakeEventSource {
  const source = FakeEventSource.all.at(-1);
  if (!source) throw new Error("no EventSource opened");
  return source;
}

beforeEach(() => {
  FakeEventSource.all = [];
  vi.stubGlobal("EventSource", FakeEventSource);
  vi.useFakeTimers();
  // No jitter: every wait is its ceiling.
  vi.spyOn(Math, "random").mockReturnValue(1);
});

afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("useLiveEvents", () => {
  it("hands each event to its handler and reports every open", () => {
    const check_result = vi.fn();
    const onOpen = vi.fn();
    renderHook(() => useLiveEvents({ check_result, onOpen }));

    const source = latest();
    expect(source.url).toBe("/api/events");
    source.open();
    expect(onOpen).toHaveBeenCalledOnce();

    source.send("check_result", '{"monitor_id":7,"status":"up"}');
    source.send("monitor_state", '{"monitor_id":7,"to":"up"}'); // no handler
    source.send("check_result", "not json");
    expect(check_result.mock.calls).toEqual([[{ monitor_id: 7, status: "up" }]]);
  });

  it("uses the newest handlers without reconnecting", () => {
    const first = vi.fn();
    const second = vi.fn();
    const { rerender } = renderHook(({ handler }) => useLiveEvents({ monitor_state: handler }), {
      initialProps: { handler: first },
    });
    rerender({ handler: second });

    latest().send("monitor_state", '{"monitor_id":1}');
    expect(first).not.toHaveBeenCalled();
    expect(second).toHaveBeenCalledOnce();
    expect(FakeEventSource.all).toHaveLength(1);
  });

  it("reconnects with a growing wait, and starts over once open", () => {
    const onOpen = vi.fn();
    renderHook(() => useLiveEvents({ onOpen }));

    latest().fail();
    expect(FakeEventSource.all[0].closed).toBe(true);
    vi.advanceTimersByTime(999);
    expect(FakeEventSource.all).toHaveLength(1);
    vi.advanceTimersByTime(1);
    expect(FakeEventSource.all).toHaveLength(2);

    latest().fail();
    vi.advanceTimersByTime(1_999);
    expect(FakeEventSource.all).toHaveLength(2);
    vi.advanceTimersByTime(1);
    expect(FakeEventSource.all).toHaveLength(3);

    // Open again: the next drop waits the shortest time again, and the
    // page is told to read the current state.
    latest().open();
    expect(onOpen).toHaveBeenCalledOnce();
    latest().fail();
    vi.advanceTimersByTime(1_000);
    expect(FakeEventSource.all).toHaveLength(4);
  });

  it("closes the stream and stops reconnecting on unmount", () => {
    const { unmount } = renderHook(() => useLiveEvents({}));
    const source = latest();
    unmount();
    expect(source.closed).toBe(true);

    const again = renderHook(() => useLiveEvents({}));
    latest().fail();
    again.unmount();
    vi.advanceTimersByTime(60_000);
    expect(FakeEventSource.all).toHaveLength(2);
  });
});

describe("retryDelay", () => {
  it.each([
    [0, 500, 1_000],
    [1, 1_000, 2_000],
    [4, 8_000, 16_000],
    [5, 15_000, 30_000],
    [50, 15_000, 30_000],
  ])("waits between half and all of the ceiling after %i failures", (attempt, low, high) => {
    expect(retryDelay(attempt, () => 0)).toBe(low);
    expect(retryDelay(attempt, () => 1)).toBe(high);
  });
});
