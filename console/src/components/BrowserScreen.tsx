import { useCallback, useEffect, useRef, useState } from "react";
import { Hand, Keyboard, Maximize } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ConnectionPill } from "./ConnectionPill";
import type { ConnState } from "./VncScreen";
import { useBridge } from "@/lib/bridge";

/** What the chat receives on Hand back, so that the agent continues by itself. */
export const HAND_BACK_MESSAGE = "I'm done in the browser. It's yours again, please continue.";

const RETRY_MS = 2000;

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

// BrowserScreen shows an agent's browser live and lets one person take it over. The server decides
// who has control and drops input from anyone else; this view only sends and shows.
export function BrowserScreen() {
  const bridge = useBridge();
  const canvas = useRef<HTMLCanvasElement>(null);
  const typing = useRef<HTMLTextAreaElement>(null);
  const ws = useRef<WebSocket | null>(null);
  const [conn, setConn] = useState<ConnState>("connecting");
  const [control, setControl] = useState<Control>({ you: false, human: false, reason: "" });
  const [page, setPage] = useState<PageState | null>(null);
  const [taking, setTaking] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [fullscreen, setFullscreen] = useState(false);
  const viewer = useRef<string | undefined>(undefined);
  const bars = useRef<HTMLDivElement>(null);
  const [ratio, setRatio] = useState(0); // height / width of the picture

  useEffect(
    () => bridge.onHostContextChanged((c) => c.availableDisplayModes && setFullscreen(c.availableDisplayModes.includes("fullscreen"))),
    [bridge],
  );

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
              setRatio(image.height / image.width);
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

  // The view is as tall as its picture, so a phone shows no empty space around it.
  useEffect(() => {
    const fit = () => {
      if (ratio && bars.current) bridge.setHeight(Math.ceil(bars.current.offsetHeight + bars.current.offsetWidth * ratio));
    };
    fit();
    window.addEventListener("resize", fit);
    return () => window.removeEventListener("resize", fit);
  }, [bridge, ratio, control]);

  const send = useCallback((msg: object) => {
    if (ws.current?.readyState === WebSocket.OPEN) ws.current.send(JSON.stringify(msg));
  }, []);

  const take = () => {
    setTaking(true);
    send({ type: "take" });
    canvas.current?.focus();
  };
  const handBack = () => {
    send({ type: "hand_back" });
    void bridge.sendMessage(HAND_BACK_MESSAGE);
  };

  useInput(canvas, control.you, send);

  // On a phone the keyboard opens only for a text field, and its keys arrive as text, not as keys.
  const onType = (e: React.FormEvent<HTMLTextAreaElement>) => {
    const text = e.currentTarget.value;
    e.currentTarget.value = "";
    if (text) send({ type: "text", text });
  };
  const onTypeKey = (e: React.KeyboardEvent) => {
    if (e.key === "Enter" || e.key === "Backspace" || e.key === "Tab") {
      e.preventDefault();
      send({ type: "key", ev: "down", key: e.key });
      send({ type: "key", ev: "up", key: e.key });
    }
  };

  const status = control.you
    ? "You have control. The agent waits."
    : control.human
      ? "Another person has control."
      : control.reason || "The agent has control. You are watching.";

  return (
    <div className="flex h-dvh flex-col">
      <div ref={bars} className="shrink-0">
        <header className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b bg-[var(--card)] px-3 py-2">
          <ConnectionPill state={conn} onReconnect={() => setAttempt((n) => n + 1)} />
          <p role="status" className="min-w-40 flex-1 text-sm text-[var(--foreground)]" dir="auto">
            {status}
          </p>
          {control.you ? (
            <Button onClick={handBack} disabled={conn !== "connected"}>
              Hand back
            </Button>
          ) : (
            <Button onClick={take} disabled={conn !== "connected" || taking || !page?.running}>
              <Hand className="size-4" />
              {taking ? "Taking over…" : "Take over"}
            </Button>
          )}
          {control.you && (
            <Button variant="outline" aria-label="Open keyboard" className="pointer-fine:hidden" onClick={() => typing.current?.focus()}>
              <Keyboard className="size-4" />
            </Button>
          )}
          {fullscreen && (
            <button
              aria-label="Toggle fullscreen"
              className="text-[var(--muted-foreground)] hover:text-[var(--foreground)]"
              onClick={() => void bridge.requestDisplayMode("fullscreen").catch(() => {})}
            >
              <Maximize className="size-4" />
            </button>
          )}
        </header>
        <p className="shrink-0 truncate border-b px-3 py-1 text-xs text-[var(--muted-foreground)]" dir="ltr" title={page?.title}>
          {page?.url || " "}
        </p>
      </div>
      <main className="relative flex min-h-0 flex-1 items-center justify-center bg-[var(--surface-sunk)]">
        <canvas
          ref={canvas}
          tabIndex={0}
          aria-label="The agent's browser"
          className={`max-h-full max-w-full outline-none ${control.you ? "touch-none ring-2 ring-[var(--primary)]" : ""} ${page?.running ? "" : "hidden"}`}
        />
        {page && !page.running && (
          <p className="px-6 text-center text-sm text-[var(--muted-foreground)]">
            The browser is closed. It opens when the agent uses it.
          </p>
        )}
        <textarea
          ref={typing}
          aria-label="Type into the browser"
          autoCapitalize="off"
          autoComplete="off"
          autoCorrect="off"
          spellCheck={false}
          onInput={onType}
          onKeyDown={onTypeKey}
          className="pointer-events-none absolute bottom-0 left-0 size-px resize-none opacity-0"
          tabIndex={-1}
        />
      </main>
    </div>
  );
}

// Mouse, wheel, touch and keys on the picture, in fractions of the picture: the page can be larger than its picture.
function useInput(ref: React.RefObject<HTMLCanvasElement | null>, active: boolean, send: (msg: object) => void) {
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
    // A finger scrolls when it moves and clicks when it does not.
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
      if (e.pointerType === "touch") touch = { x: e.clientX, y: e.clientY, moved: false };
      else press(e, "down");
    };
    const move = (e: PointerEvent) => {
      if (e.timeStamp - lastMove < 30) return;
      lastMove = e.timeStamp;
      if (e.pointerType !== "touch") return send({ type: "mouse", ev: "move", ...at(e) });
      if (!touch) return;
      // Scroll the page by as much as the finger moved over the picture of it.
      const zoom = el.width / el.getBoundingClientRect().width;
      const dx = (touch.x - e.clientX) * zoom;
      const dy = (touch.y - e.clientY) * zoom;
      if (!touch.moved && Math.abs(dx) + Math.abs(dy) < 12) return;
      send({ type: "wheel", dx, dy });
      touch = { x: e.clientX, y: e.clientY, moved: true };
    };
    const up = (e: PointerEvent) => {
      if (e.pointerType !== "touch") return press(e, "up");
      if (touch && !touch.moved) {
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
    el.addEventListener("wheel", wheel, { passive: false });
    el.addEventListener("keydown", keydown);
    el.addEventListener("keyup", keyup);
    el.addEventListener("contextmenu", menu);
    document.addEventListener("paste", paste);
    return () => {
      el.removeEventListener("pointerdown", down);
      el.removeEventListener("pointermove", move);
      el.removeEventListener("pointerup", up);
      el.removeEventListener("wheel", wheel);
      el.removeEventListener("keydown", keydown);
      el.removeEventListener("keyup", keyup);
      el.removeEventListener("contextmenu", menu);
      document.removeEventListener("paste", paste);
    };
  }, [ref, active, send]);
}
