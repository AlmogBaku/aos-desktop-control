import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { Link } from "./Link";

const answer = (status: number, body?: unknown) => new Response(body ? JSON.stringify(body) : null, { status });
afterEach(() => vi.unstubAllGlobals());

it("opens after Continue, and after the hand back says to write in the chat", async () => {
  let now = { state: "screen", screen: "one", shown: 3, guest: false, human: false, reason: "Log in", teach: false, t: 0, keep_days: 14 };
  const asked: string[] = [];
  vi.stubGlobal("fetch", async (path: string, { method, body }: { method: string; body?: string }) => {
    if (path !== "call/status") asked.push(`${method} ${path}`);
    if (path === "link") return method === "POST" ? answer(200, { name: "m-1", shown: 3 }) : answer(401);
    if (path === "call/view_open") return answer(200, { url: "https://desktop.test/view/", status: now });
    if (path === "call/control") now = { ...now, human: JSON.parse(body!).do === "take", reason: "" };
    return answer(200, now);
  });
  render(<Link />);
  await userEvent.click(await screen.findByRole("button", { name: "Continue" }));
  await userEvent.click(await screen.findByRole("button", { name: "Take over" }));
  await userEvent.click(await screen.findByRole("button", { name: "Done, hand back" }));
  await screen.findByText("Now go back to your chat and write: done");
  expect(asked).toEqual(["GET link", "POST link", "POST call/view_open", "POST call/control", "POST call/control"]);
});

it("says when the link is in use in another browser", async () => {
  vi.stubGlobal("fetch", async () => answer(403));
  render(<Link />);
  await screen.findByText("This link is in use in another browser");
  expect(screen.queryByRole("button")).toBeNull();
});
