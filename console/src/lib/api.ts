// api.ts — bridge-based API for the console (API.md §3).
//
// All calls go through the MCP Apps host bridge (no HTTP fetches, no credentials).
// The bridge is set once at app init with _setBridge(); tests inject a fake bridge
// with createFakeBridge() from ./bridge.

import type { Bridge, StatusResult } from "./bridge";

let _bridge: Bridge | null = null;

/** Inject the bridge instance. Called once from App.tsx at startup; tests use createFakeBridge(). */
export function _setBridge(bridge: Bridge): void {
  _bridge = bridge;
}

function b(): Bridge {
  if (!_bridge) throw new Error("bridge not initialized — call _setBridge() first");
  return _bridge;
}

/**
 * Obtain a ws_ticket and build the WebSocket URL with it.
 * Waits for handleReady (the open_desktop tool result) if the handle is not yet
 * available. Ticket is single-use; every (re)connect calls this.
 */
export async function getWsUrl(): Promise<string> {
  const bridge = b();
  const handle = await bridge.handleReady;
  const { ticket, url } = await bridge.wsTicket(handle);
  // Ticket goes in the WS query string only (API.md §3).
  return `${url}?ticket=${encodeURIComponent(ticket)}`;
}

/** Status shape returned by the status tool (subset surfaced to the UI). */
export interface RecStatus {
  open: boolean;
  session?: string;
  /** Milliseconds since recording start (for resume after reconnect). */
  t?: number;
}

export const api = {
  /** status tool — polls recording state from the recorder. */
  async status(): Promise<RecStatus> {
    const bridge = b();
    const handle = await bridge.handleReady;
    const s: StatusResult = await bridge.status(handle);
    return { open: s.open, session: s.session, t: s.t };
  },

  /** record_start tool. */
  async start(): Promise<{ session: string }> {
    const bridge = b();
    const handle = await bridge.handleReady;
    return bridge.recordStart(handle);
  },

  /**
   * record_stop tool, then the EXACT chat text `recording saved: <session>` (API.md §3 contract).
   * `told` is false when the recording is saved but the chat refused the message.
   */
  async stop(): Promise<{ session: string; told: boolean }> {
    const bridge = b();
    const { session } = await bridge.recordStop(await bridge.handleReady);
    const told = await bridge.sendMessage(`recording saved: ${session}`).then(
      () => true,
      () => false,
    );
    return { session, told };
  },
};

/** RecState for the recording FSM. */
export type RecState = "idle" | "recording";
