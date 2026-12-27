import { useEffect, useImperativeHandle, useRef, memo, type Ref } from "react";
import RFB from "@novnc/novnc";
import type { LiveSocket } from "@/lib/live";

export type ConnState = "connecting" | "connected" | "disconnected";

interface VncScreenProps {
  /** The desktop's stream. A new one is a clean reconnect; this component closes it. */
  channel: LiveSocket;
  onState: (s: ConnState) => void;
  /** Called when the stream closes with a specific code (e.g. 4001 = "replaced"). */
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

// VncScreen owns exactly one noVNC RFB instance per channel. It is
// MEMOIZED and MUST NOT be re-created by high-frequency parent state (the timer)
// — a careless re-render/remount tears down the live VNC connection. The parent
// passes stable props and a new channel only for an intentional reconnect.
function VncScreenImpl({ channel, onState, onCloseCode, zoomed = false, keys }: VncScreenProps) {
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

    const rfb = new RFB(el, channel as unknown as WebSocket, { shared: true });

    rfbRef.current = rfb;
    fitOrZoom(rfb, zoomedRef.current);
    rfb.resizeSession = false; // never change server geometry
    rfb.background = "transparent";

    const onConnect = () => onStateRef.current("connected");
    const onDisconnect = () => {
      onStateRef.current("disconnected");
      if (channel.closeCode) onCloseCodeRef.current?.(channel.closeCode);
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
    // The channel is the ONLY trigger for a reconnect.
  }, [channel]);

  return <div ref={containerRef} className="size-full" />;
}

// Fit keeps the desktop's shape; the desktop itself is never resized.
function fitOrZoom(rfb: RFB, zoomed: boolean) {
  rfb.scaleViewport = !zoomed;
  rfb.clipViewport = zoomed;
  rfb.dragViewport = zoomed;
}

export const VncScreen = memo(VncScreenImpl);
