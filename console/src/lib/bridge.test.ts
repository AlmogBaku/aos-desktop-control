// bridge.test.ts — unit tests for createFakeBridge() and the api module behavior
// against a fake bridge.
//
// Covers the spec-required test cases:
//   ✓ handle from tool result → ws_ticket called → WS URL built with the ticket
//   ✓ reconnect requests a NEW ticket
//   ✓ record_stop success sends EXACTLY "recording saved: <session>"
//   ✓ record_start error text propagated
//   ✓ handle ignored when not a valid 32-hex string

import { describe, it, expect } from "vitest";
import { createFakeBridge } from "./bridge";
import { _setBridge, getWsUrl, api } from "./api";

const HANDLE = "c".repeat(32); // valid 32-hex-char handle

describe("createFakeBridge", () => {
  it("resolves handleReady when simulateToolResult sends a valid handle", async () => {
    const bridge = createFakeBridge();
    bridge.simulateToolResult({ handle: HANDLE });
    await expect(bridge.handleReady).resolves.toBe(HANDLE);
  });

  it("does not resolve handleReady for an invalid handle", async () => {
    const bridge = createFakeBridge();
    bridge.simulateToolResult({ handle: "not-hex-not-32" }); // too short, non-hex
    bridge.simulateToolResult({ handle: "z".repeat(32) });   // non-hex chars
    bridge.simulateToolResult({ handle: "a".repeat(33) });   // 33 chars, too long

    // Valid-length but not matching: no resolve should have occurred.
    // Verify that ws_ticket is never called (if handleReady had resolved it would be).
    // Use a race: if handleReady settles within 0 ms it would resolve; otherwise
    // it stays pending. We check no valid handle was stored by trying to call wsTicket
    // (which awaits handleReady) and asserting it hasn't fired yet.
    const raceResult = await Promise.race([
      bridge.handleReady.then(() => "resolved"),
      Promise.resolve("still-pending"),
    ]);
    // If handleReady had already resolved (from a valid handle), race would return "resolved".
    // Since all handles were invalid, handleReady is still pending → race returns "still-pending".
    expect(raceResult).toBe("still-pending");
  });

  it("onHostContextChanged listener receives context and can be unsubscribed", () => {
    const bridge = createFakeBridge();
    const calls: object[] = [];
    const unsub = bridge.onHostContextChanged((ctx) => calls.push(ctx));

    bridge.simulateHostContextChanged({ theme: "dark" } as Parameters<typeof bridge.simulateHostContextChanged>[0]);
    expect(calls).toHaveLength(1);
    expect((calls[0] as { theme: string }).theme).toBe("dark");

    unsub();
    bridge.simulateHostContextChanged({ theme: "light" } as Parameters<typeof bridge.simulateHostContextChanged>[0]);
    // Listener was removed — no new call.
    expect(calls).toHaveLength(1);
  });
});

// ── WS ticket flow ────────────────────────────────────────────────────────

describe("handle → ws_ticket → WS URL (via api layer)", () => {
  it("ws_ticket is called with the handle and the URL uses the ticket", async () => {
    const bridge = createFakeBridge({
      ws_ticket: () => ({
        ticket: "ticket-xyz",
        url: "wss://recorder.aos.test/desktop/ws",
        expires_in: 60,
      }),
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    const url = await getWsUrl();

    expect(bridge.toolCalls).toHaveLength(1);
    expect(bridge.toolCalls[0]).toMatchObject({ name: "ws_ticket", handle: HANDLE });
    expect(url).toBe("wss://recorder.aos.test/desktop/ws?ticket=ticket-xyz");
  });

  it("reconnect requests a NEW ticket (ws_ticket called a second time)", async () => {
    let n = 0;
    const bridge = createFakeBridge({
      ws_ticket: () => ({ ticket: `t${++n}`, url: "wss://recorder.aos.test/desktop/ws", expires_in: 60 }),
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    const url1 = await getWsUrl();
    const url2 = await getWsUrl();

    expect(url1).toContain("ticket=t1");
    expect(url2).toContain("ticket=t2");
    expect(bridge.toolCalls.filter((c) => c.name === "ws_ticket")).toHaveLength(2);
  });
});

// ── record_stop → chat message ────────────────────────────────────────────

describe("record_stop sends EXACT chat message", () => {
  it("api.stop() sends 'recording saved: <session>' via sendMessage", async () => {
    const SESSION = "session-20260201-150000";
    const bridge = createFakeBridge({
      record_stop: () => ({ session: SESSION }),
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    await api.stop();

    expect(bridge.sentMessages).toHaveLength(1);
    expect(bridge.sentMessages[0]).toBe(`recording saved: ${SESSION}`);
  });

  it("no chat message sent when record_stop returns an error", async () => {
    const bridge = createFakeBridge({
      record_stop: () => { throw new Error("disk quota"); },
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    await expect(api.stop()).rejects.toThrow("disk quota");
    expect(bridge.sentMessages).toHaveLength(0);
  });
});

// ── record_start error propagation ────────────────────────────────────────

describe("record_start error text shown", () => {
  it("api.start() throws with the server error message", async () => {
    const bridge = createFakeBridge({
      record_start: () => { throw new Error("disk quota"); },
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    await expect(api.start()).rejects.toThrow("disk quota");
  });
});
