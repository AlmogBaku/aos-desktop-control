import { useEffect, useRef, type ReactNode } from "react";
import { Maximize, Minimize } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useBridge } from "@/lib/bridge";
import { useHost } from "@/lib/strings";
import { cn } from "@/lib/utils";

/** quiet: nothing to do. waiting: the person is asked for something. yours: they drive. rec: it records. */
export type Tone = "quiet" | "waiting" | "yours" | "rec";

const DOT: Record<Tone, string> = {
  quiet: "bg-muted-foreground/60",
  waiting: "bg-waiting",
  yours: "bg-primary",
  rec: "bg-rec animate-pulse",
};

interface FrameProps {
  tone: Tone;
  title: ReactNode;
  detail?: ReactNode;
  /** The page's address, shown above the picture as a browser does. */
  address?: string;
  actions?: ReactNode;
  /** Height / width of the picture; 0 when there is none to show. */
  ratio: number;
  /** Says something instead of the picture (closed, no desktop, consent). */
  panel?: ReactNode;
  /** The picture is old: keep it, dimmed. */
  stale?: boolean;
  /** A finger works in the picture: give it room to be legible. */
  touching?: boolean;
  children?: ReactNode;
}

/**
 * One frame for both views: what is happening, the one thing to do, and the picture. With room, the
 * action sits beside the status; on a phone it moves under the picture, where the thumb is.
 */
export function Frame({ tone, title, detail, address, actions, ratio, panel, stale, touching, children }: FrameProps) {
  const bridge = useBridge();
  const { t, fullscreen, canFullscreen } = useHost();
  const root = useRef<HTMLDivElement>(null);
  const picture = useRef<HTMLElement>(null);
  const inside = useRef<HTMLDivElement>(null);

  // The view is exactly as tall as what it shows, so the chat has no empty space around it.
  useEffect(() => {
    if (fullscreen) return;
    const fit = () => {
      if (!root.current || !picture.current) return;
      const around = root.current.offsetHeight - picture.current.offsetHeight; // the rows above and below
      const wanted = Math.max(root.current.offsetWidth * ratio, inside.current?.offsetHeight ?? 0, touching ? 420 : 0);
      bridge.setHeight(Math.ceil(around + wanted));
    };
    fit();
    const seen = new ResizeObserver(fit);
    for (const el of [...(root.current?.children ?? []), inside.current]) if (el && el !== picture.current) seen.observe(el);
    return () => seen.disconnect();
  }, [bridge, fullscreen, ratio, touching, !!panel, !!address, !!actions]);

  const tint = cn("transition-colors", tone === "waiting" && "bg-waiting/12", tone === "rec" && "bg-rec/10");
  const resizable = canFullscreen && (fullscreen || (ratio > 0 && !panel));
  const buttons = !!actions || resizable;

  return (
    <div ref={root} className="grid h-dvh grid-cols-[minmax(0,1fr)_auto] grid-rows-[auto_auto_minmax(0,1fr)_auto] bg-card">
      <header className={cn("col-start-1 row-start-1 flex min-h-13 items-center border-b px-3 py-2 max-[479px]:col-span-2", !buttons && "col-span-2", tint)}>
        <div role="status" className="flex min-w-0 flex-1 items-baseline gap-2.5">
          <span aria-hidden className={cn("size-2 shrink-0 rounded-full", DOT[tone])} />
          <div className="min-w-0 text-sm leading-5">
            <p className="font-medium text-foreground tabular-nums">{title}</p>
            {detail && (
              <p dir="auto" className={cn("text-pretty", tone === "quiet" ? "text-muted-foreground" : "text-foreground")}>
                {detail}
              </p>
            )}
          </div>
        </div>
      </header>

      {address !== undefined && <Address url={address} />}

      <main ref={picture} className="relative col-span-2 row-start-3 min-h-0 overflow-hidden bg-muted">
        <div className={cn("absolute inset-0 transition-opacity", stale && "opacity-45", panel && "invisible")}>{children}</div>
        {panel && (
          <div className="absolute inset-0 grid place-items-center overflow-auto">
            <div ref={inside} className="w-full max-w-md px-5 py-6 text-sm">
              {panel}
            </div>
          </div>
        )}
        {/* The picture is a page of its own; the frame around it says whose hands are on it. */}
        <div
          aria-hidden
          className={cn(
            "pointer-events-none absolute inset-0 border-[3px] opacity-0 transition-opacity duration-200",
            tone === "yours" && "border-primary opacity-100",
          )}
        />
      </main>

      {buttons && (
        <div
          className={cn(
            "flex items-center gap-2 px-3 py-2 max-[479px]:col-span-2 max-[479px]:row-start-4 max-[479px]:border-t min-[480px]:col-start-2 min-[480px]:row-start-1 min-[480px]:border-b",
            tint,
          )}
        >
          {actions}
          {resizable && (
            <Button
              look="icon"
              className="ms-auto"
              aria-label={fullscreen ? t.exitFullscreen : t.fullscreen}
              title={fullscreen ? t.exitFullscreen : t.fullscreen}
              onClick={() => void bridge.requestDisplayMode(fullscreen ? "inline" : "fullscreen").catch(() => {})}
            >
              {fullscreen ? <Minimize /> : <Maximize />}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

/** The site's name first: it is what a person checks before they type a password. */
function Address({ url }: { url: string }) {
  let host = "";
  let rest = url;
  try {
    const u = new URL(url);
    if (u.host) {
      host = u.host;
      rest = u.pathname === "/" ? "" : u.pathname;
    }
  } catch {
    // an empty or unfinished address: show it as it is
  }
  return (
    <p dir="ltr" title={url} className="col-span-2 row-start-2 min-h-7 truncate border-b px-3 py-1 text-xs leading-5 text-muted-foreground">
      {url.startsWith("http:") && "http://"}
      <span className="font-medium text-foreground">{host}</span>
      {rest}
    </p>
  );
}
