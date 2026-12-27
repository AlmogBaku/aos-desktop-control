import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { createFakeBridge, type LiveReply } from "./bridge";
import { openLive } from "./live";

const HANDLE = "a".repeat(32);
type Args = Record<string, unknown>;

/** A server that answers polls from `replies`, then holds them; input lands in `got`. */
async function start(replies: (LiveReply | Error)[], input: (a: Args) => LiveReply = () => ({})) {
  const calls: Args[] = [];
  const bridge = createFakeBridge({
    live: (a) => {
      calls.push(a);
      if (!a["conn"]) return { conn: "c1", viewer: "v1" };
      if (a["n"]) return input(a);
      if (a["close"]) return {};
      const next = replies.shift();
      if (next instanceof Error) throw next;
      return next ?? new Promise(() => {});
    },
  });
  bridge.simulateToolResult({ handle: HANDLE });
  const socket = await openLive(bridge, "v0");
  const seen: unknown[] = [];
  const codes: number[] = [];
  socket.onclose = (e) => codes.push(e.code);
  socket.onmessage = (e) => seen.push(typeof e.data === "string" ? e.data : [...new Uint8Array(e.data)]);
  return { socket, calls, seen, codes };
}

beforeEach(() => void vi.useFakeTimers());
afterEach(() => void vi.useRealTimers());

describe("LiveSocket", () => {
  it("opens with the handle and the earlier viewer, and confirms every answer", async () => {
    const { calls, seen, socket } = await start([{ seq: 1, messages: ["t{}", "bAAH/"] }, { seq: 2, messages: ["tx"] }]);
    await vi.advanceTimersByTimeAsync(1000);
    expect(calls).toEqual([{ handle: HANDLE, viewer: "v0" }, ...[0, 1, 2].map((got) => ({ handle: HANDLE, conn: "c1", got }))]);
    expect(seen).toEqual(["{}", [0, 1, 255], "x"]);
    expect(socket.viewer).toBe("v1");
  });

  it("asks again with the same number when an answer is lost", async () => {
    const { calls, codes, seen } = await start([new Error("429"), { seq: 1, messages: ["ta"] }]);
    await vi.advanceTimersByTimeAsync(1500);
    expect(calls.filter((c) => c["got"] === 0)).toHaveLength(2);
    expect([seen, codes]).toEqual([["a"], []]);
  });

  it("sends at once, then in batches, in order, and repeats a lost batch under its number", async () => {
    let lost = true;
    const got: Args[] = [];
    const { socket } = await start([], (a) => {
      got.push(a);
      if (a["n"] === 2 && lost) {
        lost = false;
        throw new Error("429");
      }
      return {};
    });
    for (const m of ["1", "2", "3"]) socket.send(m);
    socket.send(new Uint8Array([255]));
    await vi.advanceTimersByTimeAsync(2000);
    expect(got.map((a) => [a["n"], a["send"]])).toEqual([[1, ["t1"]], [2, ["t2", "t3", "b/w=="]], [2, ["t2", "t3", "b/w=="]]]);
  });

  it("stays within the chat's 10 calls a second while everything moves", async () => {
    const { socket, calls } = await start(Array.from({ length: 50 }, (_, i) => ({ seq: i + 1, messages: ["t"] })));
    const at: number[] = [];
    for (let i = 0; i < 300; i++) {
      socket.send("move");
      const before = calls.length;
      await vi.advanceTimersByTimeAsync(10);
      for (let n = before; n < calls.length; n++) at.push(i * 10);
    }
    const worst = Math.max(...at.map((t) => at.filter((x) => x >= t && x < t + 1000).length));
    expect(worst).toBeLessThanOrEqual(9); // one is left for the recording's status
  });

  it("ends with the server's code, or 1006 when the chat stops answering", async () => {
    const replaced = await start([{ seq: 1, messages: ["tlast"], closed: 4001 }]);
    await vi.advanceTimersByTimeAsync(100);
    expect([replaced.seen, replaced.codes, replaced.socket.closeCode]).toEqual([["last"], [4001], 4001]);
    const gone = await start(Array.from({ length: 9 }, () => new Error("offline")));
    await vi.advanceTimersByTimeAsync(5000);
    expect(gone.codes).toEqual([1006]);
  });
});
