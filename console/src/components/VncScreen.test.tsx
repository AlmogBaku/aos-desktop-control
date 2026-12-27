import { describe, it, expect, vi, beforeEach, afterEach } from "vitest";
import { render } from "@testing-library/react";

// Mock @novnc/novnc with a constructor spy so we can count instantiations and
// disconnect calls. This is the "smooth" correctness test: the live VNC
// connection must NOT be torn down by high-frequency parent state.
const constructed = vi.fn();
const disconnected = vi.fn();
let lastRfb: EventTarget | null = null;

vi.mock("@novnc/novnc", () => {
  class FakeRFB extends EventTarget {
    scaleViewport = false;
    resizeSession = false;
    background = "";
    constructor(_el: HTMLElement, urlOrChannel: unknown) {
      super();
      lastRfb = this;
      constructed(urlOrChannel);
    }
    disconnect() {
      disconnected();
    }
    focus() {}
    sendKey() {}
  }
  return { default: FakeRFB };
});

import { VncScreen } from "./VncScreen";

describe("VncScreen", () => {
  beforeEach(() => {
    constructed.mockClear();
    disconnected.mockClear();
  });

  it("constructs exactly one RFB instance per (url, epoch)", () => {
    render(<VncScreen url="ws://x/websockify?token=a" epoch={0} onState={() => {}} />);
    expect(constructed).toHaveBeenCalledTimes(1);
  });

  it("does NOT rebuild the RFB instance when re-rendered with stable url/epoch", () => {
    // The toolbar re-renders on every timer tick. Even if a re-render reaches
    // VncScreen (e.g. a fresh inline onState each time), the connection effect is
    // keyed on [url, epoch] only — so it must NOT re-run and tear down the live
    // RFB instance. (This exercises the effect-deps guard directly via rerender;
    // the `memo` wrapper is a separate, additive optimization that also prevents
    // the re-render from reaching here at all when props are referentially equal.)
    const url = "ws://x/websockify?token=a";
    const { rerender } = render(<VncScreen url={url} epoch={0} onState={() => {}} />);
    for (let i = 0; i < 5; i++) {
      rerender(<VncScreen url={url} epoch={0} onState={() => {}} />);
    }
    expect(constructed).toHaveBeenCalledTimes(1);
    expect(disconnected).not.toHaveBeenCalled();
  });

  it("reconnects (new RFB) when epoch bumps", () => {
    const { rerender } = render(
      <VncScreen url="ws://x/websockify?token=a" epoch={0} onState={() => {}} />,
    );
    expect(constructed).toHaveBeenCalledTimes(1);
    rerender(<VncScreen url="ws://x/websockify?token=a" epoch={1} onState={() => {}} />);
    // Old instance torn down, new one created.
    expect(disconnected).toHaveBeenCalledTimes(1);
    expect(constructed).toHaveBeenCalledTimes(2);
  });

  describe("with a browser WebSocket", () => {
    // A plain stand-in with the members on its prototype, as in browsers.
    class StubWebSocket extends EventTarget {
      binaryType = "blob";
      onerror = null;
      onmessage = null;
      onopen = null;
      constructor(public url: string, public protocols?: string[]) {
        super();
      }
      send() {}
      close() {}
      get protocol() {
        return "binary";
      }
      get readyState() {
        return 0;
      }
    }
    const orig = window.WebSocket;
    beforeEach(() => {
      (window as unknown as { WebSocket: unknown }).WebSocket = StubWebSocket;
    });
    afterEach(() => {
      window.WebSocket = orig;
    });

    it("hands noVNC a plain WebSocket that passes its raw-channel check", () => {
      render(<VncScreen url="ws://x/desktop/ws?ticket=a" epoch={0} onState={() => {}} />);
      const ch = constructed.mock.calls[0][0] as StubWebSocket;
      expect(Object.getPrototypeOf(ch)).toBe(StubWebSocket.prototype);
      // noVNC websock.js attach(): own keys + own names of the direct prototype
      const names = [...Object.keys(ch), ...Object.getOwnPropertyNames(Object.getPrototypeOf(ch))];
      for (const p of ["send", "close", "binaryType", "onerror", "onmessage", "onopen", "protocol", "readyState"]) {
        expect(names).toContain(p);
      }
      expect(ch.url).toBe("ws://x/desktop/ws?ticket=a");
      expect(ch.protocols).toEqual(["binary"]);
    });

    it("reports the close code on disconnect", () => {
      const onCloseCode = vi.fn();
      render(<VncScreen url="ws://x/desktop/ws?ticket=a" epoch={0} onState={() => {}} onCloseCode={onCloseCode} />);
      const ch = constructed.mock.calls[0][0] as StubWebSocket;
      const close = new Event("close") as Event & { code: number };
      Object.defineProperty(close, "code", { value: 4001 });
      ch.dispatchEvent(close);
      lastRfb!.dispatchEvent(new Event("disconnect"));
      expect(onCloseCode).toHaveBeenCalledWith(4001);
    });
  });
});
