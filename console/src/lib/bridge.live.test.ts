// The production bridge against a stubbed ext-apps App: initial host context reaches
// subscribers after connect, and the console asks the host for its inline height.
import { describe, it, expect, vi } from "vitest";

const sizes: unknown[] = [];
const ctx = { availableDisplayModes: ["inline", "fullscreen"] };

vi.mock("@modelcontextprotocol/ext-apps", () => {
  class App extends EventTarget {
    connect() {
      return Promise.resolve();
    }
    getHostContext() {
      return ctx;
    }
    sendSizeChanged(p: unknown) {
      sizes.push(p);
      return Promise.resolve();
    }
  }
  return {
    App,
    PostMessageTransport: class {},
    applyHostStyleVariables: () => {},
    applyDocumentTheme: () => {},
  };
});

import { createBridge, INLINE_HEIGHT } from "./bridge";

describe("createBridge", () => {
  it("delivers the initial host context to subscribers and requests the inline height", async () => {
    const seen: unknown[] = [];
    const bridge = createBridge();
    bridge.onHostContextChanged((c) => seen.push(c));
    await vi.waitFor(() => expect(sizes).toEqual([{ height: INLINE_HEIGHT }]));
    expect(seen).toEqual([ctx]);
  });
});
