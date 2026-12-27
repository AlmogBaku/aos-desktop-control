import { describe, it, expect, vi, beforeEach } from "vitest";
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

import { createFakeBridge } from "@/lib/bridge";
import { LiveSocket, openLive } from "@/lib/live";
import { VncScreen } from "./VncScreen";

const channel = async (): Promise<LiveSocket> => {
  const bridge = createFakeBridge();
  bridge.simulateToolResult({ handle: "a".repeat(32) });
  return openLive(bridge);
};

describe("VncScreen", () => {
  beforeEach(() => {
    constructed.mockClear();
    disconnected.mockClear();
  });

  it("keeps one RFB instance while the parent re-renders", async () => {
    const c = await channel();
    const { rerender } = render(<VncScreen channel={c} onState={() => {}} />);
    for (let i = 0; i < 5; i++) rerender(<VncScreen channel={c} onState={() => {}} />);
    expect(constructed).toHaveBeenCalledTimes(1);
    expect(disconnected).not.toHaveBeenCalled();
  });

  it("reconnects with a new channel", async () => {
    const { rerender } = render(<VncScreen channel={await channel()} onState={() => {}} />);
    rerender(<VncScreen channel={await channel()} onState={() => {}} />);
    expect(disconnected).toHaveBeenCalledTimes(1);
    expect(constructed).toHaveBeenCalledTimes(2);
  });

  it("hands noVNC a channel that passes its check", async () => {
    render(<VncScreen channel={await channel()} onState={() => {}} />);
    const ch = constructed.mock.calls[0]![0] as LiveSocket;
    // noVNC websock.js attach(): own keys + own names of the direct prototype
    const names = [...Object.keys(ch), ...Object.getOwnPropertyNames(Object.getPrototypeOf(ch))];
    for (const p of ["send", "close", "binaryType", "onerror", "onmessage", "onopen", "protocol", "readyState"]) {
      expect(names).toContain(p);
    }
  });

  it("reports the close code on disconnect", async () => {
    const onCloseCode = vi.fn();
    const c = await channel();
    render(<VncScreen channel={c} onState={() => {}} onCloseCode={onCloseCode} />);
    c.closeCode = 4001;
    lastRfb!.dispatchEvent(new Event("disconnect"));
    expect(onCloseCode).toHaveBeenCalledWith(4001);
  });
});
