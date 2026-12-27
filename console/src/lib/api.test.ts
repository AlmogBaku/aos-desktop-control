// api.test.ts — tests for the bridge-based api module.
//
// Each test injects a fake bridge via _setBridge() and asserts the expected
// tool calls, WS URL shape, and chat messages.

import { describe, it, expect } from "vitest";
import { createFakeBridge } from "./bridge";
import { _setBridge, api } from "./api";

// ── Helpers ────────────────────────────────────────────────────────────────

const HANDLE = "a".repeat(32); // valid 32-hex-char handle

// ── api.status ────────────────────────────────────────────────────────────

describe("api.status", () => {
  it("calls status tool and returns {open, session, t}", async () => {
    const bridge = createFakeBridge({
      status: () => ({
        ref: "s-aaaabbbb",
        open: true,
        session: "session-20260101-090000",
        t: 4200,
      }),
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    const s = await api.status();

    expect(bridge.toolCalls[0]).toMatchObject({ name: "status", handle: HANDLE });
    expect(s).toEqual({ open: true, session: "session-20260101-090000", t: 4200 });
  });
});

// ── api.start ─────────────────────────────────────────────────────────────

describe("api.start", () => {
  it("calls record_start and returns {session}", async () => {
    const bridge = createFakeBridge({
      record_start: () => ({ session: "session-20260201-100000" }),
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    const result = await api.start();

    expect(bridge.toolCalls[0]).toMatchObject({ name: "record_start", handle: HANDLE });
    expect(result.session).toBe("session-20260201-100000");
  });

  it("throws when record_start returns isError (e.g. disk quota)", async () => {
    const bridge = createFakeBridge({
      record_start: () => { throw new Error("disk quota"); },
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    await expect(api.start()).rejects.toThrow("disk quota");
  });
});

// ── api.stop ──────────────────────────────────────────────────────────────

describe("api.stop — record_stop and recording saved message", () => {
  it("calls record_stop and sends EXACT chat message 'recording saved: <session>'", async () => {
    const SESSION = "session-20260101-120000";
    const bridge = createFakeBridge({
      record_stop: () => ({ session: SESSION }),
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    const result = await api.stop();

    expect(bridge.toolCalls[0]).toMatchObject({ name: "record_stop", handle: HANDLE });
    expect(result).toEqual({ session: SESSION, told: true });
    expect(bridge.sentMessages).toHaveLength(1);
    expect(bridge.sentMessages[0]).toBe(`recording saved: ${SESSION}`);
  });

  it("record_stop error text shown (no chat message sent on error)", async () => {
    const bridge = createFakeBridge({
      record_stop: () => { throw new Error("server error"); },
    });
    _setBridge(bridge);
    bridge.simulateToolResult({ handle: HANDLE });

    await expect(api.stop()).rejects.toThrow("server error");
    expect(bridge.sentMessages).toHaveLength(0);
  });

  it("waits for handleReady before calling record_stop", async () => {
    const bridge = createFakeBridge();
    _setBridge(bridge);

    // Start stop() — should not call any tools yet
    const stopPromise = api.stop();
    expect(bridge.toolCalls).toHaveLength(0);

    // Simulate tool result arriving
    bridge.simulateToolResult({ handle: HANDLE });

    await stopPromise;
    expect(bridge.toolCalls[0]?.name).toBe("record_stop");
  });
});

// ── handle not yet available ───────────────────────────────────────────────

describe("api waits for handleReady", () => {
  it("ignores a toolresult without a valid handle", async () => {
    const bridge = createFakeBridge();
    _setBridge(bridge);

    bridge.simulateToolResult({ handle: "not-hex" });         // invalid
    bridge.simulateToolResult({ handle: "z".repeat(32) });    // non-hex
    bridge.simulateToolResult({ handle: "a".repeat(33) });    // too long

    // handleReady is still pending → no tool called yet.
    const raceResult = await Promise.race([
      bridge.handleReady.then(() => "resolved"),
      Promise.resolve("still-pending"),
    ]);
    expect(raceResult).toBe("still-pending");
    expect(bridge.toolCalls).toHaveLength(0);
  });
});
