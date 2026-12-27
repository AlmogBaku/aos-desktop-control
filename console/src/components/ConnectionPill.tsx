import { cn } from "@/lib/utils";
import type { ConnState } from "./VncScreen";

// ConnectionPill shows connection state as dot + word (never color alone).
// aria-live announces changes. Reconnecting pulses (gated by reduced-motion in CSS).
export function ConnectionPill({
  state,
  onReconnect,
}: {
  state: ConnState;
  onReconnect: () => void;
}) {
  const label =
    state === "connected"
      ? "Connected"
      : state === "connecting"
        ? "Reconnecting…"
        : "Disconnected";
  const dot =
    state === "connected"
      ? "bg-accent-teal" // brighter exact brand teal for the non-text status dot
      : state === "connecting"
        ? "bg-warning animate-pulse"
        : "bg-muted-foreground";

  return (
    <div className="flex items-center gap-2 text-sm" aria-live="polite">
      <span className={cn("inline-block size-2.5 rounded-full", dot)} />
      <span className={state === "connecting" ? "text-warning-ink" : "text-foreground"}>
        {label}
      </span>
      {state === "disconnected" && (
        <button
          className="text-primary underline underline-offset-2"
          onClick={onReconnect}
        >
          Reconnect
        </button>
      )}
    </div>
  );
}
