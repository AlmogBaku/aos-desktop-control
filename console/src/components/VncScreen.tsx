import { useEffect, useImperativeHandle, useRef, memo, type Ref } from "react";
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
  /** Full size, moved by a finger, instead of the whole desktop at once. */
  zoomed?: boolean;
  keys?: Ref<DesktopKeys>;
}

/** Types into the desktop from a phone's keyboard, which sends text instead of keys. */
export interface DesktopKeys {
  text(text: string): void;
  key(key: string): void;
}
const KEYSYM: Record<string, number> = { Enter: 0xff0d, Backspace: 0xff08, Tab: 0xff09 };

// VncScreen owns exactly one noVNC RFB instance per (url, epoch). It is
// MEMOIZED and MUST NOT be re-created by high-frequency parent state (the timer)
// — a careless re-render/remount tears down the live VNC connection. The parent
// passes stable props and bumps `epoch` only for an intentional reconnect.
function VncScreenImpl({ url, epoch, onState, onCloseCode, zoomed = false, keys }: VncScreenProps) {
  const containerRef = useRef<HTMLDivElement>(null);
  const rfbRef = useRef<RFB | null>(null);
  const onStateRef = useRef(onState);
  onStateRef.current = onState;
  const onCloseCodeRef = useRef(onCloseCode);
  onCloseCodeRef.current = onCloseCode;

  const zoomedRef = useRef(zoomed);
  zoomedRef.current = zoomed;
  useEffect(() => {
    if (rfbRef.current) fitOrZoom(rfbRef.current, zoomed);
  }, [zoomed]);

  useImperativeHandle(keys, () => ({
    // An X11 keysym is the character itself in Latin-1, and 0x01000000 + the character elsewhere.
    text: (text) => {
      for (const c of text) {
        const point = c.codePointAt(0)!;
        rfbRef.current?.sendKey(point < 0x100 ? point : 0x01000000 + point, null);
      }
    },
    key: (key) => rfbRef.current?.sendKey(KEYSYM[key]!, key),
  }));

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

    rfbRef.current = rfb;
    fitOrZoom(rfb, zoomedRef.current);
    rfb.resizeSession = false; // never change server geometry
    rfb.background = "transparent";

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
      rfbRef.current = null;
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

  return <div ref={containerRef} className="size-full" />;
}

// Fit keeps the desktop's shape; the desktop itself is never resized.
function fitOrZoom(rfb: RFB, zoomed: boolean) {
  rfb.scaleViewport = !zoomed;
  rfb.clipViewport = zoomed;
  rfb.dragViewport = zoomed;
}

export const VncScreen = memo(VncScreenImpl);
