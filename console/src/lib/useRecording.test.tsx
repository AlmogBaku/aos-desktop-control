import { describe, it, expect, beforeEach } from "vitest";
import { renderHook, act, waitFor } from "@testing-library/react";
import { createFakeBridge } from "./bridge";
import { _setBridge } from "./api";
import { useRecording, useElapsed, formatElapsed } from "./useRecording";

const HANDLE = "b".repeat(32);

// ── useRecording ──────────────────────────────────────────────────────────

describe("useRecording", () => {
  beforeEach(() => {
    const bridge = createFakeBridge({
      status: () => ({ ref: "s-aaaaaaaa", open: false }),
      record_start: () => ({ session: "session-20260101-120000" }),
      record_stop: () => ({ session: "session-20260101-120000" }),
    });
    bridge.simulateToolResult({ handle: HANDLE });
    _setBridge(bridge);
  });

  it("re-syncs from status on mount (reload recovery)", async () => {
    const bridge = createFakeBridge({
      status: () => ({ ref: "s-aaaaaaaa", open: true, session: "session-x", t: 4200 }),
    });
    bridge.simulateToolResult({ handle: HANDLE });
    _setBridge(bridge);

    const { result } = renderHook(() => useRecording());
    await waitFor(() => expect(result.current.rec.state).toBe("recording"));
    expect(result.current.rec.sessionId).toBe("session-x");
    expect(result.current.rec.seedElapsed).toBe(4200);
  });

  it("start transitions to recording and bumps the reconnect epoch", async () => {
    const bridge = createFakeBridge({
      status: () => ({ ref: "s-aaaaaaaa", open: false }),
      record_start: () => ({ session: "session-y" }),
    });
    bridge.simulateToolResult({ handle: HANDLE });
    _setBridge(bridge);

    const { result } = renderHook(() => useRecording());
    await waitFor(() => expect(result.current.rec.state).toBe("idle"));
    const epochBefore = result.current.reconnectEpoch;

    await act(async () => {
      await result.current.start();
    });

    expect(result.current.rec.state).toBe("recording");
    expect(result.current.rec.sessionId).toBe("session-y");
    expect(result.current.reconnectEpoch).toBe(epochBefore + 1);
  });

  it("stop returns to idle and clears session", async () => {
    const bridge = createFakeBridge({
      status: () => ({ ref: "s-aaaaaaaa", open: false }),
      record_stop: () => ({ session: "session-z" }),
    });
    bridge.simulateToolResult({ handle: HANDLE });
    _setBridge(bridge);

    const { result } = renderHook(() => useRecording());
    await act(async () => {
      await result.current.stop();
    });
    expect(result.current.rec.state).toBe("idle");
    expect(result.current.rec.sessionId).toBeUndefined();
  });

  it("clears a stale seedElapsed when a fresh recording starts", async () => {
    const bridge = createFakeBridge({
      status: () => ({ ref: "s-aaaaaaaa", open: true, session: "old", t: 42000 }),
      record_start: () => ({ session: "new" }),
      record_stop: () => ({ session: "old" }),
    });
    bridge.simulateToolResult({ handle: HANDLE });
    _setBridge(bridge);

    const { result } = renderHook(() => useRecording());
    await waitFor(() => expect(result.current.rec.seedElapsed).toBe(42000));

    await act(async () => { await result.current.stop(); });
    expect(result.current.rec.seedElapsed).toBe(0);

    await act(async () => { await result.current.start(); });
    expect(result.current.rec.seedElapsed).toBe(0);
  });

  it("rename updates local name without touching the server", async () => {
    const { result } = renderHook(() => useRecording());
    await waitFor(() => expect(result.current.rec.state).toBe("idle"));
    await act(async () => { result.current.rename("My session"); });
    expect(result.current.rec.name).toBe("My session");
  });

  it("record_start error propagates to the caller", async () => {
    const bridge = createFakeBridge({
      status: () => ({ ref: "s-aaaaaaaa", open: false }),
      record_start: () => { throw new Error("disk quota"); },
    });
    bridge.simulateToolResult({ handle: HANDLE });
    _setBridge(bridge);

    const { result } = renderHook(() => useRecording());
    await waitFor(() => expect(result.current.rec.state).toBe("idle"));
    await expect(act(async () => { await result.current.start(); })).rejects.toThrow("disk quota");
    // State stays idle on error
    expect(result.current.rec.state).toBe("idle");
  });
});

// ── formatElapsed ─────────────────────────────────────────────────────────

describe("formatElapsed", () => {
  it("formats mm:ss with tabular padding", () => {
    expect(formatElapsed(0)).toBe("00:00");
    expect(formatElapsed(5000)).toBe("00:05");
    expect(formatElapsed(65000)).toBe("01:05");
    expect(formatElapsed(3599000)).toBe("59:59");
  });
});

// ── useElapsed (reload seed) ──────────────────────────────────────────────

describe("useElapsed (reload seed)", () => {
  it("seeds from the server elapsed on mount mid-recording", () => {
    const { result } = renderHook(() => useElapsed("recording", 42000));
    expect(result.current).toBeGreaterThanOrEqual(42000);
  });

  it("ignores the seed when idle and resets cleanly", () => {
    const { result } = renderHook(() => useElapsed("idle", 42000));
    expect(result.current).toBe(0);
  });
});
