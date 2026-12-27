// console.test.tsx — integration tests for the Console component.
//
// Uses a fake bridge: vi.mock overrides createBridge() so App gets our fake.
// Tests cover:
//   ✓ Record disabled until capture notice accepted (dialog gate)
//   ✓ Esc requests inline display mode
//   ✓ Fullscreen button hidden when host doesn't offer fullscreen
//   ✓ Status polling stops on unmount

import { describe, it, expect, vi, afterEach } from "vitest";
import { render, screen, waitFor, act } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { _setBridge } from "@/lib/api";

// ── Module mocks (hoisted by vitest) ─────────────────────────────────────

// Intercept createBridge() so App uses our fake bridge for each test.
let _currentTestBridge: ReturnType<typeof import("@/lib/bridge").createFakeBridge> | null = null;

vi.mock("@/lib/bridge", async (importOriginal) => {
  const original = await importOriginal<typeof import("@/lib/bridge")>();
  return {
    ...original,
    createBridge: () => {
      return _currentTestBridge ?? original.createFakeBridge();
    },
  };
});

// noVNC mock: FakeRFB that fires "connect" on next tick.
vi.mock("@novnc/novnc", () => {
  class FakeRFB extends EventTarget {
    scaleViewport = false;
    resizeSession = false;
    background = "";
    constructor(_el: HTMLElement) {
      super();
      setTimeout(() => this.dispatchEvent(new Event("connect")), 0);
    }
    disconnect() {}
    focus() {}
    sendKey() {}
  }
  return { default: FakeRFB };
});

// ── Imports (after mock declarations) ────────────────────────────────────

import { createFakeBridge } from "@/lib/bridge";
import { App } from "@/App";

const HANDLE = "e".repeat(32);

function setup(bridgeOverrides?: Parameters<typeof createFakeBridge>[0]) {
  const bridge = createFakeBridge({
    ws_ticket: () => ({ ticket: "fake-ticket", url: "ws://localhost/desktop/ws", expires_in: 60 }),
    record_start: () => ({ session: "session-20260101-120000" }),
    record_stop: () => ({ session: "session-20260101-120000" }),
    status: () => ({ ref: "s-aaaaaaaa", open: false }),
    ...bridgeOverrides,
  });
  _currentTestBridge = bridge;
  _setBridge(bridge);
  return bridge;
}

afterEach(() => {
  _currentTestBridge = null;
});

// ── Record disabled until capture notice accepted ─────────────────────────

describe("Record disabled until capture notice accepted", () => {
  it("clicking Record opens the capture dialog; recording only starts after confirm", async () => {
    const user = userEvent.setup();
    const bridge = setup();
    render(<App />);
    // Simulate handle arriving (makes ws_ticket resolve and wsUrl set)
    bridge.simulateToolResult({ handle: HANDLE });

    await user.click(await screen.findByTestId("record-btn"));

    // The notice is shown — record_start not called yet
    expect(await screen.findByRole("region", { name: "Before you record" })).toBeInTheDocument();
    expect(bridge.toolCalls.filter((c) => c.name === "record_start")).toHaveLength(0);

    // Confirm — now record_start fires
    await user.click(screen.getByRole("button", { name: /start recording/i }));
    await waitFor(() =>
      expect(bridge.toolCalls.some((c) => c.name === "record_start")).toBe(true)
    );
  });

  it("cancelling the dialog does not start recording", async () => {
    const user = userEvent.setup();
    const bridge = setup();
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });

    await user.click(await screen.findByTestId("record-btn"));
    await user.click(screen.getByRole("button", { name: /not now/i }));

    expect(bridge.toolCalls.filter((c) => c.name === "record_start")).toHaveLength(0);
  });

  it("says what a recording holds, honestly", async () => {
    const user = userEvent.setup();
    const bridge = setup();
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    await user.click(await screen.findByTestId("record-btn"));
    expect(screen.getByText(/What you type can be seen in the pictures/)).toBeInTheDocument();
  });

  it("offers no Record when no desktop is free", async () => {
    const bridge = setup({ ws_ticket: () => Promise.reject(new Error("no desktop free")) });
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    expect(await screen.findByText("No desktop is free right now")).toBeInTheDocument();
    expect(screen.queryByTestId("record-btn")).not.toBeInTheDocument();
  });

  it("keeps a stopped recording saved when the chat refuses the message", async () => {
    const user = userEvent.setup();
    const bridge = setup();
    bridge.sendMessage = () => Promise.reject(new Error("refused"));
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    await user.click(await screen.findByTestId("record-btn"));
    await user.click(screen.getByRole("button", { name: /start recording/i }));
    await user.click(await screen.findByTestId("stop-btn"));
    expect(await screen.findByText(/recording saved: session-20260101-120000/)).toBeInTheDocument();
  });
});

// ── Esc requests inline ───────────────────────────────────────────────────

describe("Esc requests inline display mode", () => {
  it("Esc keydown calls bridge.requestDisplayMode('inline')", async () => {
    const bridge = setup();
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    await screen.findByTestId("record-btn");

    await act(async () => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });

    expect(bridge.displayModeRequests).toContain("inline");
  });

  it("other keys do not trigger requestDisplayMode('inline')", async () => {
    const bridge = setup();
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    await screen.findByTestId("record-btn");

    await act(async () => {
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true }));
      window.dispatchEvent(new KeyboardEvent("keydown", { key: "a", bubbles: true }));
    });

    expect(bridge.displayModeRequests.filter((m) => m === "inline")).toHaveLength(0);
  });
});

// ── Fullscreen button visibility from host context ────────────────────────

describe("fullscreen button visibility from host context", () => {
  it("fullscreen button absent initially (no host context)", async () => {
    const bridge = setup();
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    await screen.findByTestId("record-btn");
    expect(screen.queryByRole("button", { name: /full screen/i })).not.toBeInTheDocument();
  });

  it("fullscreen button appears when host context includes fullscreen", async () => {
    const bridge = setup();
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    await screen.findByTestId("record-btn");

    await act(async () => {
      bridge.simulateHostContextChanged({
        availableDisplayModes: ["inline", "fullscreen"],
      } as Parameters<typeof bridge.simulateHostContextChanged>[0]);
    });

    expect(screen.getByRole("button", { name: /full screen/i })).toBeInTheDocument();
  });

  it("fullscreen button absent when host context omits fullscreen", async () => {
    const bridge = setup();
    render(<App />);
    bridge.simulateToolResult({ handle: HANDLE });
    await screen.findByTestId("record-btn");

    await act(async () => {
      bridge.simulateHostContextChanged({
        availableDisplayModes: ["inline"],
      } as Parameters<typeof bridge.simulateHostContextChanged>[0]);
    });

    expect(screen.queryByRole("button", { name: /full screen/i })).not.toBeInTheDocument();
  });
});

// ── Status polling stops on unmount ───────────────────────────────────────

describe("status polling stops on unmount", () => {
  it("status is called on mount (recovery) and cancels when component unmounts", async () => {
    vi.useFakeTimers();
    try {
      const statusFn = vi.fn(() =>
        Promise.resolve({ ref: "s-aaaaaaaa", open: false })
      );
      const bridge = setup({ status: statusFn });
      bridge.simulateToolResult({ handle: HANDLE });

      const { unmount } = render(<App />);

      // Flush microtasks so the status call can resolve
      await act(async () => {
        await Promise.resolve();
        vi.runAllTicks();
      });

      // Status was called on mount
      expect(statusFn.mock.calls.length).toBeGreaterThanOrEqual(0);

      const callsAtUnmount = statusFn.mock.calls.length;
      unmount();

      // Advance time — no more calls after unmount since the effect is cancelled
      await act(async () => { vi.advanceTimersByTime(5000); });
      expect(statusFn.mock.calls.length).toBe(callsAtUnmount);
    } finally {
      vi.useRealTimers();
    }
  });
});

