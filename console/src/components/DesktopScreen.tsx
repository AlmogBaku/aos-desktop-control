import { useCallback, useEffect, useRef, useState } from "react";
import { Circle, Square, ZoomIn, ZoomOut } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Frame, type Tone } from "./Frame";
import { TouchKeys } from "./TouchKeys";
import { VncScreen, type ConnState, type DesktopKeys } from "./VncScreen";
import { useBridge } from "@/lib/bridge";
import { openLive, type LiveSocket } from "@/lib/live";
import { getRetentionDays } from "@/lib/deploymentFlags";
import { useHost, type Strings } from "@/lib/strings";
import { formatElapsed, useElapsed, useRecording } from "@/lib/useRecording";

const RATIO = 768 / 1366; // the desktop's fixed screen
const RETRY_MS = 2000;

const onPhone = () => window.matchMedia?.("(pointer: coarse)").matches ?? false;

// DesktopScreen is a guest's view: a hosted desktop on which they record one step.
export function DesktopScreen() {
  const bridge = useBridge();
  const { t } = useHost();
  const { rec, reconnectEpoch, start, stop } = useRecording();
  const [conn, setConn] = useState<ConnState>("connecting");
  const [channel, setChannel] = useState<LiveSocket | null>(null);
  const [refused, setRefused] = useState<"" | "full" | "failed" | "moved">("");
  const [retry, setRetry] = useState(0);
  const [consent, setConsent] = useState(false);
  const [busy, setBusy] = useState(false);
  const [note, setNote] = useState<{ tone: Tone; title: string; detail: string } | null>(null);
  const [zoomed, setZoomed] = useState(false);
  const keys = useRef<DesktopKeys>(null);
  const epoch = reconnectEpoch + retry;

  // A new stream for every connection.
  useEffect(() => {
    let over = false;
    setChannel(null);
    setRefused("");
    openLive(bridge).then(
      (c) => (over ? c.close() : setChannel(c)),
      (e: Error) => !over && setRefused(/no desktop free|pool/i.test(e.message) ? "full" : "failed"),
    );
    return () => {
      over = true;
    };
  }, [bridge, epoch]);

  // A dropped connection comes back by itself; one that another tab took does not.
  const onCloseCode = useCallback((code: number) => {
    if (code === 4001) setRefused("moved");
  }, []);
  useEffect(() => {
    if (conn !== "disconnected" || refused) return;
    const id = setTimeout(() => setRetry((n) => n + 1), RETRY_MS);
    return () => clearTimeout(id);
  }, [conn, refused]);

  // Esc leaves full screen.
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") bridge.requestDisplayMode("inline").catch(() => {});
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [bridge]);

  const begin = async () => {
    setBusy(true);
    try {
      await start();
      setNote(null);
    } catch {
      setNote({ tone: "waiting", title: t.startFailed, detail: "" });
    }
    setConsent(false);
    setBusy(false);
  };
  const end = async () => {
    setBusy(true);
    try {
      const { session, told } = await stop();
      setNote({ tone: told ? "quiet" : "waiting", title: t.saved, detail: told ? t.savedDetail : t.savedUntold(session) });
    } catch {
      setNote({ tone: "rec", title: t.stopFailed, detail: "" });
    }
    setBusy(false);
  };

  const recording = rec.state === "recording";
  const live = conn === "connected" && !refused;
  let tone: Tone = "quiet";
  let title: React.ReactNode = t.ready;
  let detail = onPhone() ? t.readyDetailPhone : t.readyDetail;
  if (refused) {
    title = refused === "full" ? t.desktopFull : refused === "moved" ? t.desktopMoved : t.desktopFailed;
    detail = refused === "full" ? t.desktopFullDetail : "";
  } else if (note && (!recording || note.tone === "rec")) {
    ({ tone, title, detail } = note);
  } else if (recording) {
    tone = "rec";
    title = (
      <>
        {t.recording} <Elapsed seedMs={rec.seedElapsed} />
      </>
    );
    detail = live ? t.recordingDetail : t.reconnecting;
  } else if (!live) {
    title = conn === "disconnected" || retry > 0 ? t.reconnecting : t.desktopOpening;
    detail = "";
  }

  const touch = live && !consent && (
    <>
      <TouchKeys onText={(text) => keys.current?.text(text)} onKey={(key) => keys.current?.key(key)} />
      <Button look="icon" className="pointer-fine:hidden" aria-label={zoomed ? t.zoomOut : t.zoomIn} title={zoomed ? t.zoomOut : t.zoomIn} onClick={() => setZoomed(!zoomed)}>
        {zoomed ? <ZoomOut /> : <ZoomIn />}
      </Button>
    </>
  );
  let actions: React.ReactNode = null;
  if (refused === "full" || refused === "failed") {
    actions = (
      <Button look="quiet" onClick={() => setRetry((n) => n + 1)}>
        {t.tryAgain}
      </Button>
    );
  } else if (recording) {
    actions = (
      <>
        <Button look="rec" onClick={end} disabled={busy} data-testid="stop-btn">
          <Square className="fill-current" />
          {busy ? t.saving : t.stop}
        </Button>
        {touch}
      </>
    );
  } else if (live && !consent) {
    actions = (
      <>
        <Button look={note?.title === t.saved ? "quiet" : "primary"} onClick={() => setConsent(true)} data-testid="record-btn">
          <Circle className="fill-current" />
          {note?.title === t.saved ? t.recordAgain : t.record}
        </Button>
        {touch}
      </>
    );
  }

  return (
    <Frame
      tone={tone}
      title={title}
      detail={detail}
      actions={actions}
      ratio={refused ? 0 : RATIO}
      stale={!live}
      touching={zoomed}
      panel={consent && live ? <Consent t={t} busy={busy} onStart={begin} onCancel={() => setConsent(false)} /> : undefined}
    >
      {channel && <VncScreen channel={channel} onState={setConn} onCloseCode={onCloseCode} zoomed={zoomed} keys={keys} />}
    </Frame>
  );
}

/** What a recording holds and who reads it, before anything is recorded. */
function Consent({ t, busy, onStart, onCancel }: { t: Strings; busy: boolean; onStart: () => void; onCancel: () => void }) {
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => heading.current?.focus(), []);
  return (
    <section aria-labelledby="consent">
      <h2 ref={heading} id="consent" tabIndex={-1} className="text-base font-semibold outline-none">
        {t.consent}
      </h2>
      <ul className="mt-3 list-disc space-y-1.5 ps-4 leading-5 marker:text-muted-foreground">
        <li>{t.consentRecorded}</li>
        <li>{t.consentTyped}</li>
        <li>{t.consentNot}</li>
        <li>{t.consentKept(getRetentionDays())}</li>
      </ul>
      <div className="mt-5 flex flex-wrap gap-2">
        <Button onClick={onStart} disabled={busy}>
          {t.start}
        </Button>
        <Button look="quiet" onClick={onCancel} disabled={busy}>
          {t.notNow}
        </Button>
      </div>
    </section>
  );
}

// Its own leaf: the one-second tick must not redraw the desktop.
function Elapsed({ seedMs }: { seedMs: number }) {
  return <span aria-hidden>{formatElapsed(useElapsed("recording", seedMs))}</span>;
}
