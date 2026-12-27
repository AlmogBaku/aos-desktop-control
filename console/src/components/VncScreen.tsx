import { useEffect, useRef, memo } from "react";
import RFB from "@novnc/novnc";

export type ConnState = "connecting" | "connected" | "disconnected";

interface VncScreenProps {
  url: string;
  // epoch: bump to force a clean reconnect (destroy + recreate the RFB
  // instance). Bumped by useRecording on start (framer attaches from a fresh
  // handshake) and by manual reconnect. Always pair with a new url (new ticket).
  epoch: number;
  onState: (s: ConnState) => void;
  /** Called when the WS closes with a specific code (e.g. 4001 = "replaced"). */
  onCloseCode?: (code: number) => void;
}

// VncScreen owns exactly one noVNC RFB instance per (url, epoch). It is
// MEMOIZED and MUST NOT be re-created by high-frequency parent state (the timer)
// — a careless re-render/remount tears down the live VNC connection. The parent
// passes stable props and bumps `epoch` only for an intentional reconnect.
function VncScreenImpl({ url, epoch, onState, onCloseCode }: VncScreenProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const onStateRef = useRef(onState);
  onStateRef.current = onState;
  const onCloseCodeRef = useRef(onCloseCode);
  onCloseCodeRef.current = onCloseCode;

  useEffect(() => {
    const el = containerRef.current;
    if (!el) return;

    onStateRef.current("connecting");

    // We open the WebSocket ourselves and hand it to noVNC as a raw channel, so we can read the
    // close code (the recorder closes with 4001 when a second connection replaces this one).
    // noVNC checks the channel's prototype for send/close/…, so it must be a plain WebSocket —
    // a subclass fails that check. jsdom has no WebSocket: fall back to the url form there.
    let lastCloseCode: number | null = null;
    let channel: WebSocket | string = url;
    if (typeof window.WebSocket === "function") {
      const ws = new window.WebSocket(url, ["binary"]);
      ws.addEventListener("close", (evt) => {
        lastCloseCode = evt.code;
      });
      channel = ws;
    }
    const rfb = new RFB(el, channel, { shared: true, wsProtocols: ["binary"] });

    rfb.scaleViewport = true; // fit + preserve aspect; do NOT resizeSession
    rfb.resizeSession = false; // never change server geometry
    rfb.background = "var(--surface-sunk)";

    const onConnect = () => onStateRef.current("connected");
    const onDisconnect = () => {
      onStateRef.current("disconnected");
      if (lastCloseCode !== null) {
        onCloseCodeRef.current?.(lastCloseCode);
      }
    };
    rfb.addEventListener("connect", onConnect);
    rfb.addEventListener("disconnect", onDisconnect);

    return () => {
      rfb.removeEventListener("connect", onConnect);
      rfb.removeEventListener("disconnect", onDisconnect);
      try {
        rfb.disconnect();
      } catch {
        /* already gone */
      }
    };
    // url + epoch are the ONLY triggers for a reconnect.
  }, [url, epoch]);

  return <div ref={containerRef} className="size-full bg-[var(--surface-sunk)]" />;
}

export const VncScreen = memo(VncScreenImpl);
