import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { Toolbar } from "./Toolbar";
import type { RecordingState } from "@/lib/useRecording";

const baseRec: RecordingState = {
  state: "recording",
  sessionId: "session-x",
  name: "",
  notes: "",
  seedElapsed: 0,
};

function props(over: Partial<React.ComponentProps<typeof Toolbar>> = {}) {
  return {
    conn: "connected" as const,
    onReconnect: vi.fn(),
    rec: baseRec,
    onRecord: vi.fn(),
    onStop: vi.fn(),
    onRename: vi.fn(),
    onNotes: vi.fn(),
    // onFullscreen omitted by default to test the hidden-by-default behavior;
    // pass explicitly to test when it should be visible.
    ...over,
  };
}

describe("Toolbar", () => {
  it("shows the session-name placeholder while recording", () => {
    render(<Toolbar {...props()} />);
    expect(screen.getByPlaceholderText(/name this session/i)).toBeInTheDocument();
  });

  it("adopts a server-driven name change into the input", () => {
    const { rerender } = render(<Toolbar {...props({ rec: { ...baseRec, name: "" } })} />);
    rerender(<Toolbar {...props({ rec: { ...baseRec, name: "Eligibility check" } })} />);
    expect(screen.getByDisplayValue("Eligibility check")).toBeInTheDocument();
  });

  it("the ⓘ button opens a popover explaining recordings train the AI (not the wizard)", async () => {
    const user = userEvent.setup();
    const onRecord = vi.fn();
    render(<Toolbar {...props({ onRecord })} />);
    const info = screen.getByRole("button", { name: /what is recording for/i });
    await user.click(info);
    expect(await screen.findByText(/teach our ai/i)).toBeInTheDocument();
    expect(onRecord).not.toHaveBeenCalled();
  });

  it("shows Record button when idle", () => {
    render(<Toolbar {...props({ rec: { ...baseRec, state: "idle" } })} />);
    expect(screen.getByTestId("record-btn")).toBeInTheDocument();
  });

  it("shows Stop button while recording", () => {
    render(<Toolbar {...props()} />);
    expect(screen.getByTestId("stop-btn")).toBeInTheDocument();
  });

  it("hides the fullscreen button when onFullscreen is undefined (host doesn't offer fullscreen)", () => {
    // Default props do not include onFullscreen — button must be absent.
    render(<Toolbar {...props()} />);
    expect(screen.queryByRole("button", { name: /fullscreen/i })).not.toBeInTheDocument();
  });

  it("shows the fullscreen button when onFullscreen is provided (host offers fullscreen)", () => {
    render(<Toolbar {...props({ onFullscreen: vi.fn() })} />);
    expect(screen.getByRole("button", { name: /fullscreen/i })).toBeInTheDocument();
  });

  it("calls onFullscreen when the fullscreen button is clicked", async () => {
    const user = userEvent.setup();
    const onFullscreen = vi.fn();
    render(<Toolbar {...props({ onFullscreen })} />);
    await user.click(screen.getByRole("button", { name: /fullscreen/i }));
    expect(onFullscreen).toHaveBeenCalledTimes(1);
  });
});
