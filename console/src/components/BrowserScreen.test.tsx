import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { BridgeContext, createFakeBridge, type MockBridge } from "@/lib/bridge";
import { BrowserScreen } from "./BrowserScreen";

const VIEWER = "b".repeat(32);

class FakeSocket {
  static all: FakeSocket[] = [];
  static OPEN = 1;
  readyState = 1;
  sent: Record<string, unknown>[] = [];
  onopen?: () => void;
  onclose?: () => void;
  onmessage?: (e: { data: string }) => void;
  constructor(public url: string) {
    FakeSocket.all.push(this);
    setTimeout(() => this.onopen?.(), 0);
  }
  send(s: string) {
    this.sent.push(JSON.parse(s));
  }
  close() {}
  receive(msg: object) {
    act(() => {
      this.onmessage?.({ data: JSON.stringify(msg) });
    });
  }
}

const socket = () => FakeSocket.all[FakeSocket.all.length - 1]!;
const control = (you: boolean, human: boolean, reason = "") => socket().receive({ type: "control", you, human, reason });

async function open(): Promise<MockBridge> {
  const bridge = createFakeBridge({
    ws_ticket: () => ({ ticket: "t", url: "ws://localhost/desktop/ws", expires_in: 60, viewer: VIEWER }),
  });
  vi.spyOn(bridge, "wsTicket");
  render(
    <BridgeContext.Provider value={bridge}>
      <BrowserScreen />
    </BridgeContext.Provider>,
  );
  bridge.simulateToolResult({ handle: "a".repeat(32), view: "browser" });
  await waitFor(() => expect(FakeSocket.all).toHaveLength(1));
  await waitFor(() => expect(socket().onmessage).toBeDefined());
  socket().receive({ type: "state", running: true, url: "https://fixture.example/", title: "Fixture" });
  await waitFor(() => expect(screen.getByRole("button", { name: /take over/i })).toBeInTheDocument());
  return bridge;
}

beforeEach(() => {
  FakeSocket.all = [];
  vi.stubGlobal("WebSocket", FakeSocket);
});
afterEach(() => vi.unstubAllGlobals());

describe("BrowserScreen", () => {
  it("shows the agent's reason, takes over, and hands back with a chat message", async () => {
    const bridge = await open();
    control(false, false, "Solve the CAPTCHA");
    expect(screen.getByText("Solve the CAPTCHA")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("button", { name: /take over/i })).toBeEnabled());
    fireEvent.click(screen.getByRole("button", { name: /take over/i }));
    expect(socket().sent).toEqual([{ type: "take" }]);
    control(true, true, "Solve the CAPTCHA");
    expect(screen.getByText("Solve the CAPTCHA")).toBeInTheDocument(); // still there while they do it
    fireEvent.click(screen.getByRole("button", { name: /hand back/i }));
    expect(socket().sent.at(-1)).toEqual({ type: "hand_back" });
    expect(bridge.sentMessages).toEqual([expect.stringMatching(/please continue/)]);
    control(false, false);
    expect(screen.getByText("Handed back")).toBeInTheDocument();
  });

  it("says so when the chat does not get the hand-back message", async () => {
    const bridge = await open();
    bridge.sendMessage = () => Promise.reject(new Error("refused"));
    control(true, true);
    fireEvent.click(screen.getByRole("button", { name: /hand back/i }));
    control(false, false);
    expect(await screen.findByText(/Write to the agent/)).toBeInTheDocument();
  });

  it("claims nothing about control while the connection is lost", async () => {
    await open();
    act(() => socket().onclose?.());
    expect(screen.getByText(/Reconnecting/)).toBeInTheDocument();
    expect(screen.queryByText("The agent is browsing")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /take over/i })).not.toBeInTheDocument();
  });

  it("returns to the chat after a hand-back from full screen", async () => {
    const bridge = await open();
    act(() => bridge.simulateHostContextChanged({ displayMode: "fullscreen", availableDisplayModes: ["inline", "fullscreen"] }));
    control(true, true);
    fireEvent.click(screen.getByRole("button", { name: /hand back/i }));
    expect(bridge.displayModeRequests).toEqual(["inline"]);
  });

  it("speaks the chat's language", async () => {
    const bridge = await open();
    act(() => bridge.simulateHostContextChanged({ locale: "he-IL" }));
    expect(screen.getByRole("button", { name: "לקיחת שליטה" })).toBeInTheDocument();
  });

  it("leaves the picture with Shift+Escape, which the page never sees", async () => {
    await open();
    control(true, true);
    fireEvent.keyDown(screen.getByLabelText("The agent's browser"), { key: "Escape", shiftKey: true });
    expect(screen.getByRole("button", { name: /hand back/i })).toHaveFocus();
    expect(socket().sent).not.toContainEqual(expect.objectContaining({ key: "Escape" }));
  });

  it("sends keys only while this person has control", async () => {
    await open();
    const picture = screen.getByLabelText("The agent's browser");
    fireEvent.keyDown(picture, { key: "a" });
    expect(socket().sent).toEqual([]);
    control(true, true);
    fireEvent.keyDown(picture, { key: "a" });
    expect(socket().sent).toEqual([{ type: "key", ev: "down", key: "a" }]);
  });

  it("sends a click as a fraction of the picture", async () => {
    await open();
    control(true, true);
    const picture = screen.getByLabelText("The agent's browser");
    picture.getBoundingClientRect = () => ({ left: 100, top: 50, width: 400, height: 200 }) as DOMRect;
    fireEvent(picture, new MouseEvent("pointerdown", { clientX: 300, clientY: 100, bubbles: true }));
    expect(socket().sent.at(-1)).toMatchObject({ type: "mouse", ev: "down", x: 0.5, y: 0.25 });
  });

  it("sends a phone's text from the keyboard field", async () => {
    await open();
    control(true, true);
    fireEvent.input(screen.getByLabelText("Type into the page"), { target: { value: "שלום" } });
    expect(socket().sent).toEqual([{ type: "text", text: "שלום" }]);
  });

  it("reconnects as the same viewer, so a dropped connection keeps control", async () => {
    const bridge = await open();
    act(() => {
      socket().onclose?.();
    });
    await waitFor(() => expect(FakeSocket.all).toHaveLength(2), { timeout: 4000 });
    expect(bridge.wsTicket).toHaveBeenLastCalledWith("a".repeat(32), VIEWER);
  });
});
