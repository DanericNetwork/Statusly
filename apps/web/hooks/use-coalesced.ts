import { useCallback, useEffect, useRef } from "react";

// Wraps a read so that a burst of calls, such as live events arriving
// faster than the backend answers, doesn't pile up requests: at most one
// runs at a time, and the calls made while it runs lead to a single run
// after it. The task shows its own errors; a failed run counts as done.
export function useCoalesced(task: () => Promise<unknown>): () => void {
  const latest = useRef(task);
  const state = useRef({ running: false, queued: false });

  useEffect(() => {
    latest.current = task;
  });

  return useCallback(() => {
    const s = state.current;
    if (s.running) {
      s.queued = true;
      return;
    }
    const run = () => {
      s.running = true;
      s.queued = false;
      const done = () => {
        s.running = false;
        if (s.queued) run();
      };
      latest.current().then(done, done);
    };
    run();
  }, []);
}
