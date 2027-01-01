import { App, PostMessageTransport, applyDocumentTheme, applyHostStyleVariables, type McpUiHostContext } from "@modelcontextprotocol/ext-apps";
import { createContext, useContext } from "react";

/** What the opening tool answered: which desktop this view shows. */
export interface Opened {
  handle: string;
  /** The agent's name for it; a guest's desktop has none. */
  name?: string;
  /** Which of the messages that show this desktop it is. */
  shown?: number;
}

/** Everything the view asks of the chat (the MCP Apps host). */
export interface Bridge {
  readonly opened: Promise<Opened>;
  /** Calls one of the server's app-only tools for this desktop. */
  call<T>(tool: string, args?: Record<string, unknown>): Promise<T>;
  /** This page was opened by a link: no chat is around it, so the person tells the agent themselves. */
  readonly link?: boolean;
  /** Writes in the chat as the person. */
  say(text: string): Promise<void>;
  /** Opens an address outside this page's sandbox. */
  openLink(url: string): Promise<void>;
  setDisplayMode(mode: "inline" | "fullscreen"): Promise<void>;
  /** The inline height this view needs; full screen ignores it. */
  setHeight(px: number): void;
  context(): McpUiHostContext | undefined;
  onContext(handler: (change: McpUiHostContext) => void): () => void;
}

export const BridgeContext = createContext<Bridge>(null!);
export const useBridge = () => useContext(BridgeContext);

export function openedBy(answer: unknown): Opened | null {
  const { handle, name, shown } = (answer ?? {}) as Record<string, unknown>;
  if (typeof handle !== "string" || !/^[0-9a-f]{32}$/.test(handle)) return null;
  return { handle, name: typeof name === "string" ? name : undefined, shown: typeof shown === "number" ? shown : undefined };
}

export function setLanguage(locale: string) {
  document.documentElement.lang = locale.split("-")[0]!;
  document.documentElement.dir = locale.startsWith("he") ? "rtl" : "ltr";
}

export function createBridge(): Bridge {
  const app = new App({ name: "aos-desktop-control-console", version: "1" }, {}, { autoResize: false });
  let height = 440; // until the view has measured itself
  let resolve!: (o: Opened) => void;
  const opened = new Promise<Opened>((r) => (resolve = r));
  const listeners = new Set<(change: McpUiHostContext) => void>();

  const show = (change: McpUiHostContext) => {
    if (change.theme) applyDocumentTheme(change.theme);
    if (change.styles?.variables) applyHostStyleVariables(change.styles.variables);
    if (change.locale) setLanguage(change.locale);
    listeners.forEach((l) => l(change));
  };

  // Registered before connect, so the first ones are not missed.
  app.addEventListener("toolresult", (r) => {
    const o = openedBy(r.structuredContent);
    if (o) resolve(o);
  });
  app.addEventListener("hostcontextchanged", show);
  app
    .connect(new PostMessageTransport(window.parent, window.parent))
    .then(() => {
      show(app.getHostContext() ?? {});
      return app.sendSizeChanged({ height });
    })
    .catch(() => {}); // no chat around this page: it keeps saying that it opens

  return {
    opened,
    call: async <T>(tool: string, args = {}) => {
      const { handle } = await opened;
      const r = await app.callServerTool({ name: tool, arguments: { handle, ...args } });
      if (r.isError) {
        const c = r.content.find((c) => c.type === "text");
        throw new Error((c?.type === "text" && c.text) || `${tool} failed`);
      }
      return r.structuredContent as T;
    },
    say: async (text) => {
      const r = await app.sendMessage({ role: "user", content: [{ type: "text", text }] });
      if (r.isError) throw new Error("the chat refused the message");
    },
    openLink: async (url) => void (await app.openLink({ url })),
    setDisplayMode: async (mode) => void (await app.requestDisplayMode({ mode })),
    setHeight: (px) => {
      height = px;
      void app.sendSizeChanged({ height }).catch(() => {}); // before the handshake: sent on connect
    },
    context: () => app.getHostContext(),
    onContext: (handler) => {
      listeners.add(handler);
      return () => listeners.delete(handler);
    },
  };
}
