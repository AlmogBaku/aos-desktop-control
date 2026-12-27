// live.ts — a view's two-way stream, carried by the `live` tool (API.md §3).
//
// It looks like a WebSocket, so noVNC and BrowserScreen use it as one. One call is always open and
// the server answers it when there is something to show; input goes in calls of its own. Everything
// travels through the chat, so the desktop needs no address of its own.

import type { Bridge, LiveReply } from "./bridge";

// The chat allows a view 10 calls a second: at most 6 polls, 3 inputs and 1 status here.
const POLL_GAP_MS = 170;
const SEND_GAP_MS = 340;
const TRIES = 4;
const TRY_AGAIN_MS = 500;

const wait = (ms: number) => new Promise((r) => setTimeout(r, ms));

export class LiveSocket {
  binaryType = "arraybuffer";
  protocol = "binary";
  readyState: number = 1; // open: openLive() returns only an open stream
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  onclose: ((e: { code: number; reason: string }) => void) | null = null;

  /** Why the stream ended; 0 while it is open. */
  closeCode = 0;

  private handler: ((e: { data: string | ArrayBuffer }) => void) | null = null;
  private queue: string[] = [];
  private sending = false;
  private batch = 0;

  constructor(
    private readonly live: (args: Record<string, unknown>) => Promise<LiveReply>,
    readonly viewer: string | undefined,
  ) {}

  get onmessage() {
    return this.handler;
  }
  /** Nothing is asked for before somebody listens. */
  set onmessage(f) {
    const first = !this.handler && f;
    this.handler = f;
    if (first) void this.poll();
  }

  send(data: string | ArrayBuffer | Uint8Array) {
    if (this.readyState !== 1) return;
    this.queue.push(typeof data === "string" ? "t" + data : "b" + toBase64(data instanceof ArrayBuffer ? new Uint8Array(data) : data));
    void this.flush();
  }

  close() {
    if (this.readyState !== 1) return;
    void this.flush().finally(() => this.live({ close: true }).catch(() => {}));
    this.end(1000);
  }

  private end(code: number) {
    if (this.readyState !== 1) return;
    this.readyState = 3;
    this.closeCode = code;
    // Later, as a WebSocket does: noVNC does not expect it inside its own close().
    setTimeout(() => this.onclose?.({ code, reason: "" }));
  }

  /** The answer to a call that may be repeated; undefined when the chat does not answer. */
  private async ask(args: Record<string, unknown>): Promise<LiveReply | undefined> {
    for (let i = 0; i < TRIES; i++) {
      if (i) await wait(TRY_AGAIN_MS);
      try {
        return await this.live(args);
      } catch {
        // busy, or the connection is away for a moment
      }
    }
    return undefined;
  }

  private async poll() {
    let got = 0;
    while (this.readyState === 1) {
      const gap = wait(POLL_GAP_MS);
      const reply = await this.ask({ got });
      if (this.readyState !== 1) return;
      if (!reply) return this.end(1006);
      got = reply.seq ?? got;
      for (const m of reply.messages ?? []) this.handler?.({ data: m[0] === "t" ? m.slice(1) : fromBase64(m.slice(1)) });
      if (reply.closed) return this.end(reply.closed);
      await gap;
    }
  }

  private async flush() {
    if (this.sending) return;
    this.sending = true;
    while (this.queue.length) {
      const gap = wait(SEND_GAP_MS);
      const send = this.queue.splice(0);
      if (!(await this.ask({ n: ++this.batch, send }))) this.end(1006);
      if (this.readyState !== 1) break;
      await gap;
    }
    this.sending = false;
  }
}

/** Opens the view's stream. viewer is the id of an earlier stream, which keeps its control. */
export async function openLive(bridge: Bridge, viewer?: string): Promise<LiveSocket> {
  const handle = await bridge.handleReady;
  const { conn, viewer: id } = await bridge.live({ handle, ...(viewer && { viewer }) });
  return new LiveSocket((args) => bridge.live({ handle, conn, ...args }), id);
}

function toBase64(bytes: Uint8Array): string {
  let s = "";
  for (const b of bytes) s += String.fromCharCode(b);
  return btoa(s);
}

function fromBase64(s: string): ArrayBuffer {
  return Uint8Array.from(atob(s), (c) => c.charCodeAt(0)).buffer;
}
