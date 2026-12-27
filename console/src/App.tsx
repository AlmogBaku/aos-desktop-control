import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { Toaster } from "@/components/ui/sonner";
import { toast } from "sonner";
import { VncScreen, type ConnState } from "@/components/VncScreen";
import { BrowserScreen } from "@/components/BrowserScreen";
import { WorkspaceState } from "@/components/WorkspaceState";
import { Toolbar } from "@/components/Toolbar";
import { StartRecordingDialog } from "@/components/StartRecordingDialog";
import { useRecording } from "@/lib/useRecording";
import { getWsUrl, _setBridge } from "@/lib/api";
import {
  BridgeContext,
  createBridge,
  useBridge,
  type Bridge,
  type ViewKind,
} from "@/lib/bridge";

// App creates the MCP Apps bridge once, wires the module-level api singleton,
// and provides the bridge via context.
export function App() {
  const bridge: Bridge = useMemo(() => createBridge(), []);
  // Wire bridge into the api module immediately (synchronous, no side effects).
  useMemo(() => { _setBridge(bridge); }, [bridge]);

  return (
    <BridgeContext.Provider value={bridge}>
      <View />
    </BridgeContext.Provider>
  );
}

// The same page serves both views; the tool result says which one it is.
function View() {
  const bridge = useBridge();
  const [view, setView] = useState<ViewKind>("desktop");
  useEffect(() => {
    bridge.viewReady.then(setView);
  }, [bridge]);
  return view === "browser" ? <BrowserScreen /> : <Console />;
}

function Console() {
  const bridge = useBridge();

  const { rec, reconnectEpoch, start, stop, rename, setNotes } = useRecording();
  const [conn, setConn] = useState<ConnState>("connecting");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [wsUrl, setWsUrl] = useState<string | null>(null);
  const [wsError, setWsError] = useState<string | null>(null);
  const [manualEpoch, setManualEpoch] = useState(0);
  // Whether the host advertises "fullscreen" as an available display mode.
  const [fullscreenAvailable, setFullscreenAvailable] = useState(false);

  const ticketEpoch = reconnectEpoch + manualEpoch;

  // Apply host theme/CSS-variables and track available display modes.
  useEffect(() => {
    // Initial context (available once bridge.connect() resolves).
    const ctx = bridge.getHostContext();
    if (ctx?.availableDisplayModes) {
      setFullscreenAvailable(ctx.availableDisplayModes.includes("fullscreen"));
    }

    const unsub = bridge.onHostContextChanged((ctx) => {
      if (ctx.availableDisplayModes !== undefined) {
        setFullscreenAvailable(ctx.availableDisplayModes.includes("fullscreen"));
      }
    });
    return unsub;
  }, [bridge]);

  // Esc inside the iframe → request inline display mode.
  useEffect(() => {
    const handler = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        bridge.requestDisplayMode("inline").catch(() => {});
      }
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [bridge]);

  // Obtain a WS ticket and build the URL every time ticketEpoch changes.
  // getWsUrl() awaits handleReady internally (blocks until open_desktop result).
  useEffect(() => {
    let cancelled = false;
    setWsUrl(null);
    setWsError(null);

    getWsUrl()
      .then((url) => {
        if (!cancelled) setWsUrl(url);
      })
      .catch((e: Error) => {
        if (cancelled) return;
        const msg = e.message.toLowerCase();
        let display = "Could not connect to the workspace.";
        if (msg.includes("no desktop free") || msg.includes("pool")) {
          display = "No desktop is available right now — try again in a minute.";
        }
        setWsError(display);
      });

    return () => { cancelled = true; };
  }, [ticketEpoch]);

  // Close code 4001 = replaced by another viewer — show state, do NOT reconnect.
  const [replaced, setReplaced] = useState(false);
  const handleCloseCode = useCallback((code: number) => {
    if (code === 4001) {
      setReplaced(true);
    }
  }, []);

  // Guard against accidental tab-close while recording.
  useEffect(() => {
    if (rec.state === "idle") return;
    const handler = (e: BeforeUnloadEvent) => {
      e.preventDefault();
      e.returnValue = "";
      return "";
    };
    window.addEventListener("beforeunload", handler);
    return () => window.removeEventListener("beforeunload", handler);
  }, [rec.state]);

  const beginRecording = useCallback(async () => {
    setDialogOpen(false);
    try {
      await start();
      toast.success("Recording started.");
    } catch (e) {
      toast.error(`Could not start recording: ${(e as Error).message}`);
    }
  }, [start]);

  const onRecord = useCallback(() => {
    setDialogOpen(true);
  }, []);

  const onStop = useCallback(async () => {
    try {
      await stop();
      toast.success("Recording saved.");
    } catch (e) {
      toast.error(`Could not finish saving: ${(e as Error).message}`);
    }
  }, [stop]);

  const onFullscreen = useCallback(() => {
    bridge.requestDisplayMode("fullscreen").catch(() => {});
  }, [bridge]);

  const onConnState = useCallback((s: ConnState) => setConn(s), []);

  // As tall as the desktop's picture (a fixed 1366x768 screen), but never too short for the
  // recording dialog on a phone.
  const screen = useRef<HTMLElement>(null);
  useEffect(() => {
    const fit = () => {
      const r = screen.current?.getBoundingClientRect();
      if (r?.width) bridge.setHeight(Math.max(340, Math.ceil(r.top + (r.width * 768) / 1366)));
    };
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, [bridge]);

  // Replaced state (code 4001): show info, no reconnect button.
  if (replaced) {
    return (
      <div
        role="status"
        aria-live="assertive"
        className="flex h-dvh items-center justify-center bg-[var(--background)] px-6"
      >
        <p className="max-w-xs text-center text-sm text-[var(--muted-foreground)]">
          This desktop was opened in another tab.
        </p>
      </div>
    );
  }

  return (
    <div className="flex h-dvh flex-col">
      <Toolbar
        conn={conn}
        onReconnect={() => setManualEpoch((e) => e + 1)}
        rec={rec}
        onRecord={onRecord}
        onStop={onStop}
        onRename={rename}
        onNotes={setNotes}
        onFullscreen={fullscreenAvailable ? onFullscreen : undefined}
      />
      <main ref={screen} className="relative min-h-0 flex-1 bg-[var(--surface-sunk)]">
        {wsUrl && (
          <VncScreen
            url={wsUrl}
            epoch={ticketEpoch}
            onState={onConnState}
            onCloseCode={handleCloseCode}
          />
        )}
        {!wsUrl && !wsError && (
          <WorkspaceState state="connecting" onReconnect={() => {}} />
        )}
        {wsError && (
          <div
            role="status"
            aria-live="assertive"
            className="absolute inset-0 flex flex-col items-center justify-center gap-4 bg-[var(--surface-sunk)] px-6 text-center"
          >
            <p className="text-base font-medium text-[var(--foreground)]">{wsError}</p>
            <button
              className="text-sm text-[var(--primary)] underline underline-offset-2"
              onClick={() => setManualEpoch((e) => e + 1)}
            >
              Try again
            </button>
          </div>
        )}
        {wsUrl && (
          <WorkspaceState
            state={conn}
            onReconnect={() => setManualEpoch((e) => e + 1)}
          />
        )}
      </main>
      <StartRecordingDialog
        open={dialogOpen}
        onConfirm={beginRecording}
        onCancel={() => setDialogOpen(false)}
      />
      <Toaster />
    </div>
  );
}
