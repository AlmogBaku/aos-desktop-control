// bridge.ts — thin wrapper around @modelcontextprotocol/ext-apps App.
// Confirmed API from node_modules/@modelcontextprotocol/ext-apps/dist/src/app.d.ts:
//   new App(info, capabilities?, options?)
//   app.connect(transport?, options?): Promise<void>
//   app.callServerTool(params, options?): Promise<CallToolResult>
//   app.sendMessage(params, options?): Promise<{...}>
//   app.requestDisplayMode(params, options?): Promise<{mode}>
//   app.getHostContext(): McpUiHostContext | undefined
//   app.addEventListener("toolresult" | "hostcontextchanged", handler)
//   app.removeEventListener(event, handler)
// Confirmed from node_modules/@modelcontextprotocol/ext-apps/dist/src/message-transport.d.ts:
//   new PostMessageTransport(eventTarget: Window, eventSource: MessageEventSource)
//   View usage: new PostMessageTransport(window.parent, window.parent)
// Confirmed from node_modules/@modelcontextprotocol/ext-apps/dist/src/styles.d.ts:
//   applyHostStyleVariables(styles: McpUiStyles, root?: HTMLElement)
//   applyDocumentTheme(theme: McpUiTheme)

import {
  App,
  PostMessageTransport,
  applyHostStyleVariables,
  applyDocumentTheme,
  type McpUiHostContext,
} from "@modelcontextprotocol/ext-apps";
import { createContext, useContext } from "react";

// ── Types ──────────────────────────────────────────────────────────────────

export interface WsTicketResult {
  ticket: string;
  url: string;
  expires_in: number;
  /** Browser view only: who this viewer is; sent again on a reconnect to keep control. */
  viewer?: string;
}

export interface StatusResult {
  ref: string;
  open: boolean;
  session?: string;
  t?: number;
}

export type ViewKind = "desktop" | "browser";

export interface Bridge {
  /** Resolves with the handle once the host sends the open_desktop tool result. */
  readonly handleReady: Promise<string>;
  /** Resolves with which view the tool result asks for: a guest desktop or an agent's browser. */
  readonly viewReady: Promise<ViewKind>;
  wsTicket(handle: string, viewer?: string): Promise<WsTicketResult>;
  recordStart(handle: string): Promise<{ session: string }>;
  recordStop(handle: string): Promise<{ session: string }>;
  status(handle: string): Promise<StatusResult>;
  /** Send a user-role chat message (used for "recording saved: <session>"). */
  sendMessage(text: string): Promise<void>;
  requestDisplayMode(mode: "inline" | "fullscreen"): Promise<void>;
  /** Ask the host for this inline height; fullscreen ignores it. */
  setHeight(px: number): void;
  getHostContext(): McpUiHostContext | undefined;
  onHostContextChanged(handler: (ctx: McpUiHostContext) => void): () => void;
}

// ── React context ──────────────────────────────────────────────────────────

// eslint-disable-next-line @typescript-eslint/no-non-null-assertion
export const BridgeContext = createContext<Bridge>(null!);
export const useBridge = () => useContext(BridgeContext);

// ── Production bridge ──────────────────────────────────────────────────────

/** Parse a CallToolResult: throw if isError, otherwise return structuredContent. */
function parseResult<T>(
  result: { isError?: boolean; content: Array<{ type: string; text?: string }>; structuredContent?: unknown },
  toolName: string
): T {
  if (result.isError) {
    const text = result.content
      .map((c) => (c.type === "text" ? (c.text ?? "") : ""))
      .join(" ")
      .trim();
    throw new Error(text || `${toolName} failed`);
  }
  return result.structuredContent as T;
}

function applyLocale(locale: string): void {
  document.documentElement.lang = locale.split("-")[0]!;
  document.documentElement.dir = locale.startsWith("he") ? "rtl" : "ltr";
}

/**
 * Create the live bridge that connects to the MCP Apps host via window.parent.
 * Connection starts immediately; handleReady resolves when the host sends the
 * open_desktop tool result (carrying structuredContent.handle).
 * Applies host theme + CSS variables whenever hostcontextchanged fires.
 */
export function createBridge(): Bridge {
  const app = new App({ name: "aos-desktop-console", version: "0.1.0" }, {}, {
    autoResize: false,
  });

  let height = 440; // until the view has measured itself

  let resolveHandle!: (h: string) => void;
  const handleReady = new Promise<string>((r) => {
    resolveHandle = r;
  });

  let resolveView!: (v: ViewKind) => void;
  const viewReady = new Promise<ViewKind>((r) => {
    resolveView = r;
  });

  // Register before connect to avoid missing the initial notification.
  app.addEventListener("toolresult", (params) => {
    const sc = (params as { structuredContent?: Record<string, unknown> }).structuredContent;
    if (sc && typeof sc["handle"] === "string" && /^[0-9a-f]{32}$/.test(sc["handle"])) {
      resolveHandle(sc["handle"]);
      resolveView(sc["view"] === "browser" ? "browser" : "desktop");
    }
  });

  // Subscribers see the initial context once connect() resolves, then every change: reading
  // getHostContext() before the handshake returns nothing.
  const ctxListeners = new Set<(ctx: McpUiHostContext) => void>();

  // Apply theme + CSS variables on every host-context-changed.
  app.addEventListener("hostcontextchanged", (ctx) => {
    ctxListeners.forEach((l) => l(ctx));
    if (ctx.theme) applyDocumentTheme(ctx.theme);
    if (ctx.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
    if (ctx.locale) applyLocale(ctx.locale);
  });

  // Connect in the background — callers use handleReady to await the handle.
  app
    .connect(new PostMessageTransport(window.parent, window.parent))
    .then(() => {
      // Apply initial context (available after connect).
      const ctx = app.getHostContext();
      if (ctx?.theme) applyDocumentTheme(ctx.theme);
      if (ctx?.styles?.variables) applyHostStyleVariables(ctx.styles.variables);
      if (ctx?.locale) applyLocale(ctx.locale);
      if (ctx) ctxListeners.forEach((l) => l(ctx));
      // The console fills its frame (h-dvh), so autoResize would echo the host's default back;
      // ask for the view's own height instead (the host caps it; fullscreen ignores it).
      return app.sendSizeChanged({ height });
    })
    .catch(() => {
      // Connection failure — handleReady stays pending; app shows connecting state.
    });

  return {
    handleReady,
    viewReady,
    wsTicket: (handle, viewer) =>
      app
        .callServerTool({ name: "ws_ticket", arguments: viewer ? { handle, viewer } : { handle } })
        .then((r) => parseResult<WsTicketResult>(r as Parameters<typeof parseResult>[0], "ws_ticket")),
    recordStart: (handle) =>
      app
        .callServerTool({ name: "record_start", arguments: { handle } })
        .then((r) => parseResult<{ session: string }>(r as Parameters<typeof parseResult>[0], "record_start")),
    recordStop: (handle) =>
      app
        .callServerTool({ name: "record_stop", arguments: { handle } })
        .then((r) => parseResult<{ session: string }>(r as Parameters<typeof parseResult>[0], "record_stop")),
    status: (handle) =>
      app
        .callServerTool({ name: "status", arguments: { handle } })
        .then((r) => parseResult<StatusResult>(r as Parameters<typeof parseResult>[0], "status")),
    sendMessage: (text) =>
      app
        .sendMessage({ role: "user", content: [{ type: "text", text }] })
        .then(() => {}),
    requestDisplayMode: (mode) =>
      app.requestDisplayMode({ mode }).then(() => {}),
    setHeight: (px) => {
      height = px;
      void app.sendSizeChanged({ height }).catch(() => {}); // before the handshake: sent on connect
    },
    getHostContext: () => app.getHostContext(),
    onHostContextChanged: (handler) => {
      ctxListeners.add(handler);
      return () => {
        ctxListeners.delete(handler);
      };
    },
  };
}

// ── Test fake bridge ───────────────────────────────────────────────────────

export interface MockBridge extends Bridge {
  /** Simulate the host sending a tool result (sets the handle). */
  simulateToolResult(structuredContent: Record<string, unknown>): void;
  /** Simulate a host-context-changed notification. */
  simulateHostContextChanged(ctx: McpUiHostContext): void;
  /** Recorded callServerTool calls: [{name, handle}] */
  toolCalls: { name: string; handle: string }[];
  /** Recorded sendMessage calls */
  sentMessages: string[];
  /** Recorded requestDisplayMode calls */
  displayModeRequests: string[];
}

type ToolName = "ws_ticket" | "record_start" | "record_stop" | "status";

type ToolResponseMap = {
  ws_ticket?: () => Promise<WsTicketResult> | WsTicketResult;
  record_start?: () => Promise<{ session: string }> | { session: string };
  record_stop?: () => Promise<{ session: string }> | { session: string };
  status?: () => Promise<StatusResult> | StatusResult;
};

const DEFAULT_RESPONSES: Required<ToolResponseMap> = {
  ws_ticket: () => ({ ticket: "fake-ticket-00", url: "ws://localhost:18090/desktop/ws", expires_in: 60 }),
  record_start: () => ({ session: "session-20260101-120000" }),
  record_stop: () => ({ session: "session-20260101-120000" }),
  status: () => ({ ref: "s-aaaaaaaa", open: false }),
};

export function createFakeBridge(overrides?: ToolResponseMap): MockBridge {
  let resolveHandle!: (h: string) => void;
  const handleReady = new Promise<string>((r) => {
    resolveHandle = r;
  });

  let resolveView!: (v: ViewKind) => void;
  const viewReady = new Promise<ViewKind>((r) => {
    resolveView = r;
  });

  let hostCtx: McpUiHostContext | undefined;
  const ctxListeners: ((ctx: McpUiHostContext) => void)[] = [];
  const toolCalls: { name: string; handle: string }[] = [];
  const sentMessages: string[] = [];
  const displayModeRequests: string[] = [];

  const responses: Required<ToolResponseMap> = { ...DEFAULT_RESPONSES, ...overrides };

  async function callTool<N extends ToolName>(name: N, handle: string) {
    toolCalls.push({ name, handle });
    // eslint-disable-next-line @typescript-eslint/no-explicit-any
    const result = await (responses[name] as () => any)();
    return result;
  }

  return {
    handleReady,
    viewReady,
    wsTicket: (handle) => callTool("ws_ticket", handle) as Promise<WsTicketResult>,
    recordStart: (handle) => callTool("record_start", handle) as Promise<{ session: string }>,
    recordStop: (handle) => callTool("record_stop", handle) as Promise<{ session: string }>,
    status: (handle) => callTool("status", handle) as Promise<StatusResult>,
    sendMessage: async (text) => { sentMessages.push(text); },
    requestDisplayMode: async (mode) => { displayModeRequests.push(mode); },
    setHeight: () => {},
    getHostContext: () => hostCtx,
    onHostContextChanged: (handler) => {
      ctxListeners.push(handler);
      return () => {
        const i = ctxListeners.indexOf(handler);
        if (i >= 0) ctxListeners.splice(i, 1);
      };
    },

    // Test simulation helpers
    simulateToolResult: (sc) => {
      if (typeof sc["handle"] === "string" && /^[0-9a-f]{32}$/.test(sc["handle"])) {
        resolveHandle(sc["handle"]);
        resolveView(sc["view"] === "browser" ? "browser" : "desktop");
      }
    },
    simulateHostContextChanged: (ctx) => {
      hostCtx = ctx;
      for (const l of ctxListeners) l(ctx);
    },

    // Spies
    toolCalls,
    sentMessages,
    displayModeRequests,
  };
}
