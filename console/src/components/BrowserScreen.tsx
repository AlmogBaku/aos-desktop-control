import { useCallback, useEffect, useRef, useState } from "react";
import { Hand, ZoomIn, ZoomOut } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Frame, type Tone } from "./Frame";
import { TouchKeys } from "./TouchKeys";
import type { ConnState } from "./VncScreen";
import { useBridge } from "@/lib/bridge";
import { useHost } from "@/lib/strings";
import { usePicture } from "@/lib/usePicture";

const RETRY_MS = 2000;
const WIDE = { w: 1280, h: 720 }; // until the first picture arrives

interface Control {
  you: boolean;
  human: boolean;
  reason: string;
}
interface PageState {
  running: boolean;
  url: string;
  title: string;
}

const onPhone = () => window.matchMedia?.("(pointer: coarse)").matches ?? false;

// BrowserScreen shows an agent's browser live and lets one person take it over. The server decides
// who has control and drops input from anyone else; this view only sends and shows.
export function BrowserScreen() {
  const bridge = useBridge();
  const { t, fullscreen, canFullscreen } = useHost();
  const canvas = useRef<HTMLCanvasElement>(null);
  const handBackButton = useRef<HTMLButtonElement>(null);
  const ws = useRef<WebSocket | null>(null);
  const [conn, setConn] = useState<ConnState>("connecting");
  const [control, setControl] = useState<Control>({ you: false, human: false, reason: "" });
  const [page, setPage] = useState<PageState | null>(null);
  const [taking, setTaking] = useState(false);
  const [handed, setHanded] = useState<"" | "sent" | "failed">("");
  const [attempt, setAttempt] = useState(0);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const viewer = useRef<string | undefined>(undefined);
  const { zoomed, zoom, pan, pinch } = usePicture(canvas, size);

  // One connection at a time, reopened by itself: a phone drops it whenever the screen locks.
  useEffect(() => {
    let over = false;
    let retry: ReturnType<typeof setTimeout> | undefined;
    const again = () => {
      if (over) return;
      setConn("disconnected");
      setTaking(false);
      retry = setTimeout(() => setAttempt((n) => n + 1), RETRY_MS);
    };
    setConn("connecting");
    (async () => {
      const handle = await bridge.handleReady;
      const t = await bridge.wsTicket(handle, viewer.current);
      if (over) return;
      viewer.current = t.viewer;
      const socket = new WebSocket(`${t.url}?ticket=${encodeURIComponent(t.ticket)}`);
      ws.current = socket;
      socket.onopen = () => setConn("connected");
      socket.onclose = again;
      socket.onmessage = async (e: MessageEvent) => {
        if (typeof e.data !== "string") {
          // createImageBitmap needs no blob: or data: source, which the chat's sandbox may refuse.
          const image = await createImageBitmap(e.data as Blob);
          const el = canvas.current;
          if (el) {
            if (el.width !== image.width || el.height !== image.height) {
              el.width = image.width;
              el.height = image.height;
              setSize({ w: image.width, h: image.height });
            }
            el.getContext("2d")?.drawImage(image, 0, 0);
          }
          image.close();
          return;
        }
        const msg = JSON.parse(e.data);
        if (msg.type === "state") setPage(msg);
        if (msg.type === "control") {
          setControl(msg);
          setTaking(false);
          if (msg.human || msg.reason) setHanded("");
        }
      };
    })().catch(again);
    return () => {
      over = true;
      clearTimeout(retry);
      ws.current?.close();
      ws.current = null;
    };
  }, [bridge, attempt]);

  const send = useCallback((msg: object) => {
    if (ws.current?.readyState === WebSocket.OPEN) ws.current.send(JSON.stringify(msg));
  }, []);

  // A phone cannot show a whole page in a legible size: it gets the full screen and starts zoomed in.
  useEffect(() => {
    if (!onPhone()) return;
    zoom(control.you);
    if (canFullscreen) void bridge.requestDisplayMode(control.you ? "fullscreen" : "inline").catch(() => {});
    // Only when control changes hands.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [control.you]);

  const take = () => {
    setTaking(true);
    send({ type: "take" });
    canvas.current?.focus();
  };
  const handBack = () => {
    send({ type: "hand_back" });
    setHanded("sent");
    bridge.sendMessage(t.handBackMessage).catch(() => setHanded("failed"));
    // Back to the chat, where the agent answers.
    if (fullscreen) void bridge.requestDisplayMode("inline").catch(() => {});
  };

  useInput(canvas, control.you, send, { pan, pinch, leave: () => handBackButton.current?.focus() });

  const live = conn === "connected";
  const open = !!page?.running;
  let tone: Tone = "quiet";
  let title = t.watching;
  let detail = "";
  if (!live) {
    title = page ? t.reconnecting : t.opening;
    detail = control.you ? t.stillYours : "";
  } else if (control.you) {
    tone = "yours";
    title = t.yours;
    detail = control.reason || t.yoursDetail;
  } else if (control.human) {
    title = t.other;
  } else if (control.reason) {
    tone = "waiting";
    title = t.asking;
    detail = control.reason;
  } else if (handed) {
    title = t.handed;
    detail = handed === "sent" ? t.handedDetail : t.handedFailed;
    if (handed === "failed") tone = "waiting";
  } else if (page && !open) {
    title = t.closed;
    detail = t.closedDetail;
  }

  const press = (key: string) => {
    send({ type: "key", ev: "down", key });
    send({ type: "key", ev: "up", key });
  };

  const actions = !live ? null : control.you ? (
    <>
      <Button ref={handBackButton} onClick={handBack}>
        {t.handBack}
      </Button>
      <TouchKeys onText={(text) => send({ type: "text", text })} onKey={press} />
      <Button look="icon" className="pointer-fine:hidden" aria-label={zoomed ? t.zoomOut : t.zoomIn} title={zoomed ? t.zoomOut : t.zoomIn} onClick={() => zoom(!zoomed)}>
        {zoomed ? <ZoomOut /> : <ZoomIn />}
      </Button>
    </>
  ) : open ? (
    <Button look={tone === "waiting" && !handed ? "primary" : "quiet"} onClick={take} disabled={taking}>
      <Hand />
      {taking ? t.takingOver : control.human ? t.takeAnyway : t.takeOver}
    </Button>
  ) : null;

  const shown = size.w ? size : WIDE;
  return (
    <Frame
      tone={tone}
      title={title}
      detail={detail}
      address={open ? page.url : undefined}
      actions={actions}
      ratio={page && !open ? 0 : shown.h / shown.w}
      stale={!live}
      touching={control.you && onPhone()}
    >
      <canvas
        ref={canvas}
        tabIndex={control.you ? 0 : -1}
        aria-label={t.picture}
        aria-keyshortcuts="Shift+Escape"
        className={`absolute top-0 left-0 origin-top-left outline-none ${control.you ? "touch-none" : ""} ${open ? "" : "hidden"}`}
      />
    </Frame>
  );
}

interface Moves {
  pan: (dx: number, dy: number) => { dx: number; dy: number };
  pinch: (by: number, cx: number, cy: number) => void;
  /** Shift+Escape: every other key belongs to the page. */
  leave: () => void;
}

// Mouse, wheel, touch and keys on the picture, in fractions of the picture: the page can be larger than its picture.
function useInput(ref: React.RefObject<HTMLCanvasElement | null>, active: boolean, send: (msg: object) => void, moves: Moves) {
  const latest = useRef(moves);
  latest.current = moves;
  useEffect(() => {
    const el = ref.current;
    if (!el || !active) return;
    const at = (e: MouseEvent) => {
      const r = el.getBoundingClientRect();
      return {
        x: (e.clientX - r.left) / r.width,
        y: (e.clientY - r.top) / r.height,
      };
    };
    const button = (e: MouseEvent) => (["left", "middle", "right"] as const)[e.button] ?? "left";
    // One finger moves the picture, then scrolls the page; it clicks when it does not move. Two fingers zoom.
    const fingers = new Map<number, { x: number; y: number }>();
    let touch: { x: number; y: number; moved: boolean } | null = null; // in screen pixels
    let lastMove = 0;
    let lastDown = { t: 0, count: 0 };

    const press = (e: PointerEvent, ev: "down" | "up") =>
      send({ type: "mouse", ev, ...at(e), button: button(e), count: lastDown.count });
    const down = (e: PointerEvent) => {
      e.preventDefault();
      el.focus();
      el.setPointerCapture?.(e.pointerId);
      lastDown = { t: e.timeStamp, count: e.timeStamp - lastDown.t < 400 ? Math.min(lastDown.count + 1, 3) : 1 };
      if (e.pointerType !== "touch") return press(e, "down");
      fingers.set(e.pointerId, { x: e.clientX, y: e.clientY });
      touch = fingers.size === 1 ? { x: e.clientX, y: e.clientY, moved: false } : null;
    };
    const move = (e: PointerEvent) => {
      if (e.pointerType !== "touch") {
        if (e.timeStamp - lastMove < 30) return;
        lastMove = e.timeStamp;
        return send({ type: "mouse", ev: "move", ...at(e) });
      }
      const was = fingers.get(e.pointerId);
      if (!was) return;
      fingers.set(e.pointerId, { x: e.clientX, y: e.clientY });
      if (fingers.size === 2) {
        const other = [...fingers].find(([id]) => id !== e.pointerId)![1];
        const gap = (p: { x: number; y: number }) => Math.hypot(p.x - other.x, p.y - other.y) || 1;
        const box = el.parentElement!.getBoundingClientRect();
        latest.current.pinch(gap({ x: e.clientX, y: e.clientY }) / gap(was), (e.clientX + other.x) / 2 - box.left, (e.clientY + other.y) / 2 - box.top);
        return;
      }
      if (!touch) return;
      const dx = touch.x - e.clientX;
      const dy = touch.y - e.clientY;
      if (!touch.moved && Math.abs(dx) + Math.abs(dy) < 8) return;
      touch = { x: e.clientX, y: e.clientY, moved: true };
      const left = latest.current.pan(dx, dy);
      const zoom = el.width / el.getBoundingClientRect().width; // page pixels for one screen pixel
      if (left.dx || left.dy) send({ type: "wheel", dx: left.dx * zoom, dy: left.dy * zoom });
    };
    const up = (e: PointerEvent) => {
      if (e.pointerType !== "touch") return press(e, "up");
      fingers.delete(e.pointerId);
      if (touch && !touch.moved && e.type === "pointerup") {
        press(e, "down");
        press(e, "up");
      }
      touch = null;
    };
    const wheel = (e: WheelEvent) => {
      e.preventDefault();
      send({ type: "wheel", dx: e.deltaX, dy: e.deltaY });
    };
    const isPaste = (e: KeyboardEvent) => (e.ctrlKey || e.metaKey) && e.key.toLowerCase() === "v";
    const key = (ev: "down" | "up") => (e: KeyboardEvent) => {
      if (e.key === "Escape" && e.shiftKey) {
        e.preventDefault();
        if (ev === "down") {
          send({ type: "key", ev: "up", key: "Shift" });
          latest.current.leave();
        }
        return;
      }
      if (isPaste(e)) return; // the paste event brings this device's own clipboard
      e.preventDefault();
      e.stopPropagation(); // Escape belongs to the page, not to fullscreen
      send({ type: "key", ev, key: e.key === "Meta" ? "Control" : e.key });
    };
    const keydown = key("down");
    const keyup = key("up");
    const paste = (e: ClipboardEvent) => {
      const text = e.clipboardData?.getData("text");
      if (!text || document.activeElement !== el) return;
      send({ type: "key", ev: "up", key: "Control" });
      send({ type: "text", text });
    };
    const menu = (e: Event) => e.preventDefault();

    el.addEventListener("pointerdown", down);
    el.addEventListener("pointermove", move);
    el.addEventListener("pointerup", up);
    el.addEventListener("pointercancel", up);
    el.addEventListener("wheel", wheel, { passive: false });
    el.addEventListener("keydown", keydown);
    el.addEventListener("keyup", keyup);
    el.addEventListener("contextmenu", menu);
    document.addEventListener("paste", paste);
    return () => {
      el.removeEventListener("pointerdown", down);
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      el.removeEventListener("pointercancel", up);
      el.removeEventListener("wheel", wheel);
      el.removeEventListener("keydown", keydown);
      el.removeEventListener("keyup", keyup);
      el.removeEventListener("contextmenu", menu);
      document.removeEventListener("paste", paste);
    };
  }, [ref, active, send]);
}
