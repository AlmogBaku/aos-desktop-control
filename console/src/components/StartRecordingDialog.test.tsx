import { describe, it, expect, vi, beforeEach } from "vitest";
import { render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { StartRecordingDialog } from "./StartRecordingDialog";

// ── Meta-tag helpers ──────────────────────────────────────────────────────

function setMeta(name: string, content: string): void {
  let el = document.querySelector<HTMLMetaElement>(`meta[name="${name}"]`);
  if (!el) {
    el = document.createElement("meta");
    el.name = name;
    document.head.appendChild(el);
  }
  el.content = content;
}

function clearAosMeta(): void {
  ["aos-retention-days"].forEach(
    (name) => document.querySelector(`meta[name="${name}"]`)?.remove(),
  );
}

// ── Tests ─────────────────────────────────────────────────────────────────

describe("StartRecordingDialog", () => {
  beforeEach(() => {
    clearAosMeta();
  });

  it("renders the capture notice with retention days from meta tag", () => {
    setMeta("aos-retention-days", "14");
    render(
      <StartRecordingDialog open onConfirm={() => {}} onCancel={() => {}} />,
    );
    expect(screen.getByText(/Kept 14 days/)).toBeInTheDocument();
  });

  it("shows generic retention text when retention tag is missing", () => {
    // No aos-retention-days tag set
    render(
      <StartRecordingDialog open onConfirm={() => {}} onCancel={() => {}} />,
    );
    expect(
      screen.getByText(/Kept for the deployment's retention period/),
    ).toBeInTheDocument();
  });

  it("uses retention value from meta tag", () => {
    setMeta("aos-retention-days", "30");
    render(
      <StartRecordingDialog open onConfirm={() => {}} onCancel={() => {}} />,
    );
    expect(screen.getByText(/Kept 30 days/)).toBeInTheDocument();
  });

  it("never mentions a training environment", () => {
    render(
      <StartRecordingDialog open onConfirm={() => {}} onCancel={() => {}} />,
    );
    expect(screen.queryByText(/training/i)).not.toBeInTheDocument();
  });

  it("calls onConfirm when Start recording is clicked", async () => {
    const user = userEvent.setup();
    const onConfirm = vi.fn();
    render(
      <StartRecordingDialog open onConfirm={onConfirm} onCancel={() => {}} />,
    );
    await user.click(screen.getByRole("button", { name: /start recording/i }));
    expect(onConfirm).toHaveBeenCalled();
  });

  it("calls onCancel when Not now is clicked", async () => {
    const user = userEvent.setup();
    const onCancel = vi.fn();
    render(
      <StartRecordingDialog open onConfirm={() => {}} onCancel={onCancel} />,
    );
    await user.click(screen.getByRole("button", { name: /not now/i }));
    expect(onCancel).toHaveBeenCalled();
  });

  it("has no session name input (removed per spec)", () => {
    render(
      <StartRecordingDialog open onConfirm={() => {}} onCancel={() => {}} />,
    );
    expect(screen.queryByRole("textbox", { name: /session name/i })).not.toBeInTheDocument();
  });
});
