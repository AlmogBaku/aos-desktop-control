import { Loader2, PlugZap } from "lucide-react";
import { Button } from "@/components/ui/button";
import type { ConnState } from "./VncScreen";

// WorkspaceState gives the dominant surface — the remote desktop — a voice when
// there is nothing to show yet. PRODUCT principle 3 ("Status over silence"): a
// connecting or dropped link must never read as a blank cream void. The toolbar
// pill also carries the state, but the operator's eyes are here, so the recovery
// path lives here too. Hidden entirely once connected (the desktop is the work).
//
// Rendered as an overlay above the VNC canvas (never remounting VncScreen, which
// would tear down the live RFB connection — see VncScreen's note).
export function WorkspaceState({
  state,
  onReconnect,
}: {
  state: ConnState;
  onReconnect: () => void;
}) {
  if (state === "connected") return null;
  const connecting = state === "connecting";

  return (
    <div
      // assertive so a drop is announced even though the toolbar pill is polite;
      // a vanished desktop is the kind of state the operator must hear about.
      role="status"
      aria-live={connecting ? "polite" : "assertive"}
      className="absolute inset-0 flex flex-col items-center justify-center gap-4 bg-surface-sunk px-6 text-center"
    >
      {connecting ? (
        <>
          <Loader2
            className="size-8 text-muted-foreground motion-reduce:animate-none animate-spin"
            strokeWidth={1.75}
          />
          <div className="flex flex-col gap-1">
            <p className="text-base font-medium text-foreground">
              Connecting to the workspace…
            </p>
            <p className="max-w-sm text-sm text-muted-foreground">
              Reaching the remote desktop. This usually takes a moment.
            </p>
          </div>
        </>
      ) : (
        <>
          <span className="flex size-12 items-center justify-center rounded-full bg-warning/15 text-warning-ink">
            <PlugZap className="size-6" strokeWidth={1.75} />
          </span>
          <div className="flex flex-col gap-1">
            <p className="text-base font-medium text-foreground">
              Workspace disconnected
            </p>
            <p className="max-w-sm text-sm text-muted-foreground">
              The link to the remote desktop dropped. Your recording, if any, is
              safe — reconnect to pick up where you left off.
            </p>
          </div>
          <Button onClick={onReconnect} className="mt-1">
            <PlugZap className="size-4" />
            Reconnect
          </Button>
        </>
      )}
    </div>
  );
}
