import { memo } from "react";
import { useElapsed, formatElapsed } from "@/lib/useRecording";
import type { RecState } from "@/lib/api";

// RecTimer is an isolated leaf: it owns the 1s tick so the timer re-renders only
// itself, never the parent toolbar or VncScreen (a remount would drop the VNC
// connection). Tabular figures keep the width stable as it counts.
function RecTimerImpl({ state, seedMs = 0 }: { state: RecState; seedMs?: number }) {
  const ms = useElapsed(state, seedMs);
  if (state === "idle") return null;
  return (
    <span className="tabular text-base" aria-label={`Elapsed ${formatElapsed(ms)}`}>
      {formatElapsed(ms)}
    </span>
  );
}

export const RecTimer = memo(RecTimerImpl);
