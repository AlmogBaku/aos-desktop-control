import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Circle, Hand, Square } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Consent } from "./Consent";
import { Frame, type Tone } from "./Frame";
import { useBridge } from "@/lib/bridge";
import { useHost } from "@/lib/strings";
import { listen, type Voice } from "@/lib/voice";

const POLL_MS = 2000;
const FIRST_SHAPE = 1366 / 768; // a new screen's width / height (machine/service.py)
const WORK_RATIO = 0.72; // height / width of this view while a person works in it; the screen follows

/** The server's `status` answer. */
export interface Status {
  state: "closed" | "starting" | "headless" | "screen";
  screen?: string;
  guest: boolean;
  human: boolean;
  reason?: string;
  recording?: string;
  /** How long it has recorded, in ms. */
  t: number;
  voice?: string;
  keep_days: number;
}

interface Note {
  tone: Tone;
  title: string;
  detail?: string;
}

const onPhone = () => window.matchMedia?.("(pointer: coarse)").matches ?? false;

/**
 * A live desktop: a person watches it, takes control, records what they do, and hands it back. The
 * picture is Selkies' own page. Who has control is the server's decision; this view asks and shows.
 */
export function Screen() {
  const bridge = useBridge();
  const { t, fullscreen, canFullscreen } = useHost();
  const live = useRef<HTMLIFrameElement>(null);
  const voice = useRef<Voice | null>(null);
  const area = useRef<HTMLDivElement>(null);
  const saved = useRef(""); // the recording that the agent has not heard of yet
  const [status, setStatus] = useState<Status | null>(null);
  const [lost, setLost] = useState(false);
  const [view, setView] = useState({ screen: "", url: "" });
  const [shape, setShape] = useState(FIRST_SHAPE);
  const [note, setNote] = useState<Note | null>(null);
  const [consent, setConsent] = useState(false);
  const [busy, setBusy] = useState<"" | "open" | "take" | "record">("");

  const refresh = useCallback(async () => {
    try {
      setStatus(await bridge.call<Status>("status"));
      setLost(false);
    } catch {
      setLost(true);
    }
  }, [bridge]);
  useEffect(() => {
    void refresh();
    const id = setInterval(() => document.visibilityState === "visible" && void refresh(), POLL_MS);
    return () => clearInterval(id);
  }, [refresh]);

  // Asks for an address of the live picture. It also opens the desktop when that is closed, so it
  // runs by itself only for a screen that is open already: an old message in the chat opens nothing.
  const open = useCallback(async () => {
    setBusy("open");
    try {
      const { url, status: now } = await bridge.call<{ url: string; status: Status }>("view_open");
      setStatus(now);
      setView({ screen: now.screen ?? "", url });
      setShape(FIRST_SHAPE);
      setNote(null);
    } catch (e) {
      const full = /in use/.test((e as Error).message);
      setNote({ tone: "waiting", title: full ? t.full : t.failed, detail: full ? t.fullDetail : undefined });
    }
    setBusy("");
  }, [bridge, t]);
  const screen = status?.state === "screen" ? status.screen : undefined;
  useEffect(() => {
    if (screen && screen !== view.screen) void open();
  }, [screen, view.screen, open]);

  // A file the person downloads: this page's sandbox cannot save it (server/internal/view/page.js).
  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      if (e.source !== live.current?.contentWindow || e.data?.type !== "aos-desktop:file") return;
      if (String(e.data.url).startsWith(view.url)) void bridge.openLink(e.data.url).catch(() => {});
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [bridge, view.url]);

  const yours = !!status?.human && !status.guest;
  const recording = !!status?.recording;

  // A phone shows a desktop in a legible size only on its full screen.
  useEffect(() => {
    if (onPhone() && canFullscreen) void bridge.setDisplayMode(yours ? "fullscreen" : "inline").catch(() => {});
  }, [bridge, yours, canFullscreen]);

  // The recording can end without this view: the desktop closes, or the chat does.
  useEffect(() => {
    if (!recording) void stopVoice();
  }, [recording]);
  useEffect(() => () => void stopVoice(), []);
  async function stopVoice() {
    const v = voice.current;
    voice.current = null;
    await v?.stop();
  }

  const tell = (message: string, told: Note) =>
    bridge.say(message).then(
      () => setNote(told),
      () => setNote({ ...told, tone: "waiting", detail: t.untold(message) }),
    );

  const take = async () => {
    setBusy("take");
    setNote(null);
    await bridge.call<Status>("control", { do: "take" }).then(setStatus, refresh);
    setBusy("");
    live.current?.focus();
  };

  const start = async (withVoice: boolean) => {
    setBusy("record");
    let talk = withVoice;
    try {
      if (withVoice) {
        // The microphone first: a person who is asked for it must not already be recorded.
        voice.current = await listen((at, mime, audio) => bridge.call("speech", { at, mime, audio })).catch(() => null);
        talk = !!voice.current;
      }
      await bridge.call("record_start");
      setNote({ tone: "rec", title: t.recording, detail: talk ? t.recordingTalk : withVoice ? t.noVoice : t.recordingQuiet });
    } catch {
      void stopVoice();
      setNote({ tone: "waiting", title: t.startFailed });
    }
    setConsent(false);
    await refresh();
    setBusy("");
    live.current?.focus();
  };

  /** Ends the recording; false when it still runs. */
  const stop = async () => {
    setBusy("record");
    await stopVoice();
    let ok = true;
    try {
      const { session } = await bridge.call<{ session: string }>("record_stop");
      const { name } = await bridge.opened;
      saved.current = `recording saved: ${name ? `${name}/` : ""}${session}`;
      if (status?.guest) await tell(saved.current, { tone: "quiet", title: t.saved, detail: t.savedDetail });
      else setNote({ tone: "yours", title: t.savedOwn, detail: t.savedOwnDetail });
    } catch {
      ok = false;
      setNote({ tone: "rec", title: t.stopFailed });
    }
    await refresh();
    setBusy("");
    return ok;
  };

  const handBack = async () => {
    if (recording && !(await stop())) return;
    // The screen keeps the shape it has now, whatever becomes of this view.
    const box = area.current?.getBoundingClientRect();
    if (box?.height) setShape(box.width / box.height);
    await bridge.call<Status>("control", { do: "hand_back" }).then(setStatus, refresh);
    const message = [t.handBackMessage, saved.current].filter(Boolean).join("\n");
    saved.current = "";
    await tell(message, { tone: "quiet", title: t.handed, detail: t.handedDetail });
    // Back to the chat, where the agent answers.
    if (fullscreen) void bridge.setDisplayMode("inline").catch(() => {});
  };

  const shown = !!screen && screen === view.screen;
  let says: Note & { time?: number };
  let actions: ReactNode = null;
  if (!status || busy === "open" || status.state === "starting" || (screen && !shown && !note)) {
    says = { tone: "quiet", title: lost ? t.reconnecting : t.opening };
  } else if (lost) {
    says = { tone: "quiet", title: t.reconnecting };
  } else if (!shown) {
    const closed = status.state === "closed";
    says = note?.tone === "waiting" ? note : { tone: "quiet", title: closed ? t.closed : t.headless, detail: closed ? t.closedDetail : undefined };
    actions = (
      <Button look="quiet" onClick={open}>
        {note?.tone === "waiting" ? t.tryAgain : closed ? t.openAgain : t.showScreen}
      </Button>
    );
  } else if (recording) {
    says = { tone: "rec", title: t.recording, detail: t.recordingQuiet, ...(note?.tone === "rec" ? note : {}), time: status.t };
    actions = (
      <Button look="rec" onClick={stop} disabled={!!busy}>
        <Square className="fill-current" />
        {busy ? t.saving : t.stop}
      </Button>
    );
  } else if (status.guest) {
    says = note ?? { tone: "quiet", title: t.ready, detail: t.readyDetail };
    actions = !consent && (
      <Button look={note?.title === t.saved ? "quiet" : "primary"} onClick={() => setConsent(true)}>
        <Circle className="fill-current" />
        {note?.title === t.saved ? t.recordAgain : t.record}
      </Button>
    );
  } else if (yours) {
    says = note ?? { tone: "yours", title: t.yours, detail: status.reason || t.yoursDetail };
    actions = !consent && (
      <>
        <Button onClick={handBack} disabled={!!busy}>
          {t.handBack}
        </Button>
        <Button look="quiet" onClick={() => setConsent(true)} disabled={!!busy}>
          <Circle className="fill-current" />
          {t.record}
        </Button>
      </>
    );
  } else {
    says = status.reason ? { tone: "waiting", title: t.asking, detail: status.reason } : (note ?? { tone: "quiet", title: t.watching });
    actions = (
      <Button look={status.reason ? "primary" : "quiet"} onClick={take} disabled={!!busy}>
        <Hand />
        {busy === "take" ? t.takingOver : t.takeOver}
      </Button>
    );
  }

  const works = shown && status!.human;
  return (
    <Frame
      tone={says.tone}
      title={says.time === undefined ? says.title : <Elapsed title={says.title} ms={says.time} />}
      detail={says.detail}
      actions={actions}
      ratio={!shown && actions ? 0 : works ? WORK_RATIO : 1 / shape}
      stale={lost}
      touching={works && onPhone()}
      panel={
        consent && works && !recording ? (
          <Consent guest={status!.guest} voice={status!.voice} days={status!.keep_days} busy={!!busy} onStart={start} onCancel={() => setConsent(false)} />
        ) : undefined
      }
    >
      {view.url && shown && (
        <div ref={area} className="grid size-full place-items-center [container-type:size]">
          <iframe
            key={view.url}
            ref={live}
            src={view.url}
            title={t.picture}
            allow="microphone *; camera *; clipboard-read *; clipboard-write *; autoplay *"
            className="size-full border-0"
            style={works ? undefined : { width: `min(100cqw, 100cqh * ${shape})`, height: `min(100cqh, 100cqw / ${shape})` }}
          />
        </div>
      )}
    </Frame>
  );
}

/** Its own leaf: the one-second tick must not draw the desktop again. */
function Elapsed({ title, ms }: { title: string; ms: number }) {
  const [now, setNow] = useState(ms);
  useEffect(() => {
    setNow(ms);
    const from = Date.now() - ms;
    const id = setInterval(() => setNow(Date.now() - from), 1000);
    return () => clearInterval(id);
  }, [ms]);
  const s = Math.floor(now / 1000);
  return (
    <>
      {title} <span aria-hidden>{`${Math.floor(s / 60)}:${String(s % 60).padStart(2, "0")}`}</span>
    </>
  );
}
