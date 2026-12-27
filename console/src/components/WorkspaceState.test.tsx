import { describe, it, expect, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { WorkspaceState } from "./WorkspaceState";

describe("WorkspaceState", () => {
  it("renders nothing once connected (the desktop is the work)", () => {
    const { container } = render(
      <WorkspaceState state="connected" onReconnect={vi.fn()} />,
    );
    expect(container).toBeEmptyDOMElement();
  });

  it("announces the connecting state politely", () => {
    render(<WorkspaceState state="connecting" onReconnect={vi.fn()} />);
    expect(screen.getByText(/connecting to the workspace/i)).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveAttribute("aria-live", "polite");
  });

  it("announces a drop assertively and offers an in-surface Reconnect", async () => {
    const user = userEvent.setup();
    const onReconnect = vi.fn();
    render(<WorkspaceState state="disconnected" onReconnect={onReconnect} />);
    expect(screen.getByText(/workspace disconnected/i)).toBeInTheDocument();
    // A vanished desktop must be announced, not just shown.
    expect(screen.getByRole("status")).toHaveAttribute("aria-live", "assertive");
    await user.click(screen.getByRole("button", { name: /reconnect/i }));
    expect(onReconnect).toHaveBeenCalledTimes(1);
  });
});
