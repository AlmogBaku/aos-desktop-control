import { useCallback, useEffect, useRef, useState } from "react";
import { api, type RecState } from "./api";

// useRecording drives the recording FSM against the control plane via the bridge.
// It owns the authoritative state (idle/recording), the session id, and a locally-ticked
// elapsed timer.
//
// Status is polled once on mount (recovery after reload mid-recording).
// The timer lives in useElapsed so the 1 s tick re-renders only the timer leaf,
// never VncScreen (a remount would tear down the VNC connection).

export interface RecordingState {
  state: RecState;
  sessionId?: string;
  /** Server's elapsed-ms at the last status sync (reload recovery). */
  seedElapsed: number;
  /** Local-only convenience fields kept for Toolbar rendering. */
  name: string;
  notes: string;
}

const initial: RecordingState = {
  state: "idle",
  name: "",
  notes: "",
  seedElapsed: 0,
};

export function useRecording() {
  const [rec, setRec] = useState<RecordingState>(initial);
  // reconnectEpoch bumps to trigger a clean VNC reconnect when recording starts
  // so the server-side framer attaches from a fresh handshake.
  const [reconnectEpoch, setReconnectEpoch] = useState(0);

  // Re-sync from the server on mount (page reload mid-recording recovery).
  useEffect(() => {
    let cancelled = false;
    api
      .status()
      .then((s) => {
        if (cancelled) return;
        const state: RecState = s.open ? "recording" : "idle";
        setRec({
          state,
          sessionId: s.session,
          name: "",
          notes: "",
          seedElapsed: s.t ?? 0,
        });
      })
      .catch(() => {
        // bridge not ready yet / server down — stay idle
      });
    return () => {
      cancelled = true;
    };
  }, []);

  const start = useCallback(async () => {
    const { session: sessionId } = await api.start();
    // Reconnect so the framer attaches from the handshake.
    setReconnectEpoch((e) => e + 1);
    setRec((r) => ({
      ...r,
      state: "recording",
      sessionId,
      seedElapsed: 0,
    }));
    return sessionId;
  }, []);

  const stop = useCallback(async () => {
    await api.stop();
    setRec((r) => ({
      ...r,
      state: "idle",
      sessionId: undefined,
      seedElapsed: 0,
    }));
  }, []);

  // Local-only helpers kept for Toolbar UI; values are not persisted to the server.
  const rename = useCallback((name: string) => {
    setRec((r) => ({ ...r, name }));
  }, []);

  const setNotes = useCallback((notes: string) => {
    setRec((r) => ({ ...r, notes }));
  }, []);

  return { rec, reconnectEpoch, start, stop, rename, setNotes };
}

// useElapsed returns a locally-ticked elapsed-ms value while recording.
// Lives in its own hook so the 1 s tick re-renders only its leaf.
//
// seedMs is the server's reported elapsed at mount (from status), so a
// page reload mid-recording shows the correct running time instead of 00:00.
export function useElapsed(state: RecState, seedMs = 0): number {
  const [ms, setMs] = useState(0);
  const startRef = useRef<number | null>(null);
  const accumRef = useRef(0);
  const seededRef = useRef(false);

  // Seed the accumulator from the server's elapsed once (reload recovery).
  if (!seededRef.current && seedMs > 0 && state !== "idle") {
    accumRef.current = seedMs;
    seededRef.current = true;
    if (ms === 0) setMs(seedMs);
  }

  useEffect(() => {
    if (state === "recording") {
      startRef.current = Date.now();
      const id = setInterval(() => {
        if (startRef.current != null) {
          setMs(accumRef.current + (Date.now() - startRef.current));
        }
      }, 1000);
      return () => clearInterval(id);
    }
    if (state === "idle") {
      startRef.current = null;
      accumRef.current = 0;
      seededRef.current = false;
      setMs(0);
    }
  }, [state]);

  return ms;
}

export function formatElapsed(ms: number): string {
  const total = Math.floor(ms / 1000);
  const m = Math.floor(total / 60);
  const s = total % 60;
  return `${String(m).padStart(2, "0")}:${String(s).padStart(2, "0")}`;
}
