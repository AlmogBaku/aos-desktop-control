import { act, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { BridgeContext, type Bridge } from "@/lib/bridge";
import { Screen, type Status } from "./Screen";

const listen = vi.hoisted(() => vi.fn());
vi.mock("@/lib/voice", () => ({ listen }));

const HANDLE = "a".repeat(32);
let server: Status;
let calls: string[];
let said: string[];
let refuses: boolean;

/** A server that keeps one desktop's state, behind a chat. */
function chat(name?: string): Bridge {
  const tools: Record<string, (a: Record<string, unknown>) => unknown> = {
    status: () => ({ ...server }),
    view_open: () => {
      server = { ...server, state: "screen", screen: "one", view: "view" };
      return { url: "https://desktop.test/view/", status: server };
    },
    control: (a) => {
      if (refuses) throw new Error("no answer");
      return (server = { ...server, human: a.do === "take", reason: a.do === "take" ? server.reason : "" });
    },
    record_start: () => ((server = { ...server, recording: "session-1" }), { session: "session-1" }),
    record_stop: () => ((server = { ...server, recording: undefined }), { session: "session-1" }),
  };
  return {
    opened: Promise.resolve({ handle: HANDLE, name, shown: 1 }),
    call: async <T,>(tool: string, args: Record<string, unknown> = {}) => {
      if (tool !== "status") calls.push([tool, args.do].filter(Boolean).join(" "));
      return tools[tool]!(args) as T;
    },
    say: async (text) => void said.push(text),
    openLink: async () => {},
    setDisplayMode: async () => {},
    setHeight: () => {},
    context: () => undefined,
    onContext: () => () => {},
  };
}
const show = (bridge: Bridge) => render(<BridgeContext.Provider value={bridge}><Screen /></BridgeContext.Provider>);
const press = async (name: string | RegExp) => userEvent.click(await screen.findByRole("button", { name }));

/** What Selkies' page passes on from the server. */
const news = (status: Status | null) =>
  act(async () => {
    const source = (screen.getByTitle("Live desktop") as HTMLIFrameElement).contentWindow;
    window.dispatchEvent(new MessageEvent("message", { source, data: { type: "aos-desktop-control:status", status } }));
  });

beforeEach(() => {
  calls = [];
  said = [];
  refuses = false;
  server = { state: "screen", screen: "one", shown: 1, guest: false, human: false, teach: false, t: 0, keep_days: 14, voice: "api.openai.com" };
  listen.mockReset().mockResolvedValue({ stop: async () => {} });
});

it("opens a closed desktop only when the person asks", async () => {
  server = { ...server, state: "closed", screen: undefined };
  show(chat("m-1"));
  await screen.findByText("The desktop is closed");
  expect(calls).toEqual([]);
  await press("Open it again");
  expect(await screen.findByTitle("Live desktop")).toHaveAttribute("src", "https://desktop.test/view/");
});

it("says what the agent needs, and hands back with a message to the chat", async () => {
  server.reason = "Log in to the bank";
  show(chat("m-1"));
  await screen.findByText("Log in to the bank");
  await press("Take over");
  await screen.findByText("You have control");
  expect(screen.queryByRole("button", { name: "Record" })).toBeNull(); // only to teach the agent
  await press("Done, hand back");
  await screen.findByText("Handed back");
  expect(calls).toEqual(["view_open", "control take", "control hand_back"]);
  expect(said).toEqual(["I'm done on the desktop. It's yours again, please continue."]);
});

it("pastes what it can read, and else what the person pastes into the field", async () => {
  server.human = true;
  show(chat("m-1"));
  const picture = await screen.findByTitle<HTMLIFrameElement>("Live desktop");
  const sent = vi.spyOn(picture.contentWindow!, "postMessage").mockImplementation(() => {});
  const readText = vi.fn().mockResolvedValueOnce("from a link").mockRejectedValue(new Error("not in a chat"));
  vi.stubGlobal("navigator", Object.create(navigator, { clipboard: { value: { readText } } }));
  await press("Paste");
  await waitFor(() => expect(sent).toHaveBeenLastCalledWith({ type: "aos-desktop-control:paste", text: "from a link" }, "*"));
  await press("Paste");
  await userEvent.click(await screen.findByLabelText("Paste or type here"));
  await userEvent.paste("in a chat");
  expect(sent).toHaveBeenLastCalledWith({ type: "aos-desktop-control:paste", text: "in a chat" }, "*");
  await screen.findByRole("button", { name: "Done, hand back" });
  vi.unstubAllGlobals();
});

it("takes over on a double-click on the picture, and only says so on a single one", async () => {
  show(chat("m-1"));
  const picture = await screen.findByTitle<HTMLIFrameElement>("Live desktop");
  await screen.findByRole("button", { name: "Take over" });
  const click = (count: number) =>
    act(async () => void window.dispatchEvent(new MessageEvent("message", { source: picture.contentWindow, data: { type: "aos-desktop-control:click", count } })));
  await click(1);
  await screen.findByText("Double-click to take over");
  expect(calls).toEqual(["view_open"]);
  await click(2);
  await screen.findByText("You have control");
  await click(1);
  await click(2);
  expect(screen.queryByText("Double-click to take over")).toBeNull();
  expect(calls).toEqual(["view_open", "control take"]);
});

it("does not tell the agent that it has control when the hand back failed", async () => {
  server.human = true;
  show(chat("m-1"));
  refuses = true;
  await press("Done, hand back");
  await screen.findByText("That did not work. Try again.");
  expect(said).toEqual([]);
  refuses = false;
  await press("Done, hand back");
  await screen.findByText("Handed back");
});

it("leaves the picture to a newer message until the person asks for it here", async () => {
  server = { ...server, shown: 2, view: "newer" };
  show(chat("m-1"));
  await screen.findByText("The desktop is shown elsewhere");
  expect(calls).toEqual([]);
  await press("Show here");
  await screen.findByTitle("Live desktop");
  await news({ ...server, view: "newer" }); // the other message takes it back
  await screen.findByText("The desktop is shown elsewhere", {}, { timeout: 4000 });
  expect(screen.queryByTitle("Live desktop")).toBeNull();
});

it("records nothing before the person agrees, and tells the agent on hand back", async () => {
  server = { ...server, human: true, teach: true };
  show(chat("m-1"));
  await press("Record");
  await screen.findByText(/deleted after 14 days/);
  expect(calls).toEqual(["view_open"]);
  await press("Not now");
  expect(screen.getByRole("button", { name: "Record" })).toHaveFocus();
  await press("Record");
  await press("Start recording");
  expect(listen).toHaveBeenCalledOnce();
  await press("Stop");
  expect(said).toEqual([]); // the agent cannot act yet
  await press("Done, hand back");
  await waitFor(() => expect(said[0]).toMatch(/recording saved: m-1\/session-1$/));
});

it("records without a voice when the person says so, or when the microphone is refused", async () => {
  server = { ...server, guest: true, human: true };
  show(chat());
  await press("Record");
  await userEvent.click(screen.getByRole("checkbox"));
  await press("Start recording");
  expect(listen).not.toHaveBeenCalled();
  await press("Stop");
  await screen.findByText("Saved, thank you");
  expect(said).toEqual(["recording saved: session-1"]); // the guest's agent reads exactly this

  listen.mockRejectedValue(new Error("refused"));
  await press("Record again");
  await press("Start recording");
  await screen.findByText("The microphone is off. Your voice is not recorded.");
  await act(async () => {});
});

it("hears what changes from the open picture, and does not ask", async () => {
  const bridge = chat("m-1");
  show(bridge);
  await screen.findByTitle("Live desktop");
  const asked = vi.spyOn(bridge, "call");
  await news({ ...server, human: true });
  await screen.findByText("You have control");
  await act(() => new Promise((r) => setTimeout(r, 2500)));
  expect(asked).not.toHaveBeenCalled();
  expect(screen.queryByText("Connection lost. Reconnecting…")).toBeNull();
  server = { ...server, state: "closed", screen: undefined };
  await news(null); // the picture's address ended: ask the server
  await screen.findByText("The desktop is closed");
});

it("without a picture asks once each time it comes into sight, and again when there was no answer", async () => {
  vi.useFakeTimers();
  let see: (on: boolean) => void = () => {};
  vi.stubGlobal("IntersectionObserver", class {
    constructor(tell: (e: { isIntersecting: boolean }[]) => void) {
      see = (on) => tell([{ isIntersecting: on }]);
    }
    observe() {}
    disconnect() {}
  });
  server = { ...server, state: "closed", screen: undefined };
  const bridge = chat("m-1");
  const asked = vi.fn().mockRejectedValueOnce(new Error("no answer")).mockImplementation(async () => server);
  bridge.call = asked;
  try {
    show(bridge);
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(asked).toHaveBeenCalledTimes(2);
    see(false);
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(asked).toHaveBeenCalledTimes(2);
    see(true);
    await act(() => vi.advanceTimersByTimeAsync(60_000));
    expect(asked).toHaveBeenCalledTimes(3);
  } finally {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  }
});
