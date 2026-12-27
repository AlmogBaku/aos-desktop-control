import { useCallback, useEffect, useRef, useState, type RefObject } from "react";

const PINCH_MAX = 2; // screen pixels for one picture pixel

/**
 * Lays a picture out inside its box: all of it, or zoomed so that a small screen can read and hit it.
 * A zoomed picture fills the box's height, so a finger moves it sideways and scrolls the page up and down.
 */
export function usePicture(picture: RefObject<HTMLCanvasElement | null>, size: { w: number; h: number }) {
  const [zoomed, setZoomed] = useState(false);
  const at = useRef({ scale: 0, x: 0, y: 0 });

  const place = useCallback(
    (scale: number, x: number, y: number) => {
      const el = picture.current;
      const box = el?.parentElement;
      if (!el || !box || !size.w) return;
      const fit = Math.min(box.clientWidth / size.w, box.clientHeight / size.h);
      const s = Math.min(Math.max(scale, fit), Math.max(fit, PINCH_MAX));
      const axis = (pos: number, room: number, length: number) => (length <= room ? (room - length) / 2 : Math.min(0, Math.max(room - length, pos)));
      at.current = { scale: s, x: axis(x, box.clientWidth, size.w * s), y: axis(y, box.clientHeight, size.h * s) };
      el.style.width = `${size.w * s}px`;
      el.style.height = `${size.h * s}px`;
      el.style.transform = `translate(${at.current.x}px, ${at.current.y}px)`;
      setZoomed(s > fit * 1.01);
    },
    [picture, size.w, size.h],
  );

  const reset = useCallback(
    (zoom: boolean) => {
      const box = picture.current?.parentElement;
      if (!box || !size.w) return;
      const scale = zoom ? Math.max(box.clientHeight / size.h, 0.6) : 0;
      place(scale, (box.clientWidth - size.w * scale) / 2, 0); // the middle of a page holds what matters
    },
    [picture, place, size.w, size.h],
  );

  const want = useRef(false);
  const zoom = useCallback(
    (on: boolean) => {
      want.current = on;
      reset(on);
    },
    [reset],
  );

  useEffect(() => {
    const box = picture.current?.parentElement;
    if (!box) return;
    const seen = new ResizeObserver(() => reset(want.current));
    seen.observe(box);
    return () => seen.disconnect();
  }, [picture, reset]);

  /** Moves the picture under a finger; returns what is left over for the page to scroll. */
  const pan = useCallback(
    (dx: number, dy: number) => {
      const before = at.current;
      place(before.scale, before.x - dx, before.y - dy);
      return { dx: dx - (before.x - at.current.x), dy: dy - (before.y - at.current.y) };
    },
    [place],
  );
  /** Zooms around a point of the box. */
  const pinch = useCallback(
    (by: number, cx: number, cy: number) => {
      const { scale, x, y } = at.current;
      place(scale * by, x, y);
      const real = at.current.scale / scale; // the zoom has limits
      place(at.current.scale, cx - (cx - x) * real, cy - (cy - y) * real);
    },
    [place],
  );

  return { zoomed, zoom, pan, pinch };
}
