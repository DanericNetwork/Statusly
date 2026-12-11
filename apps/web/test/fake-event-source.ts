// A stand-in for the browser's EventSource that tests drive by hand. Stub it
// with vi.stubGlobal("EventSource", FakeEventSource) and clear `all` before
// each test.
export class FakeEventSource extends EventTarget {
  static all: FakeEventSource[] = [];
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  closed = false;

  constructor(readonly url: string) {
    super();
    FakeEventSource.all.push(this);
  }

  // The stream opened last.
  static latest(): FakeEventSource {
    const source = FakeEventSource.all.at(-1);
    if (!source) throw new Error("no EventSource opened");
    return source;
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
