import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { flushSync } from "react-dom";
import { ArrowLeft, Circle, ClipboardPaste, Hand, Square, X } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Consent } from "./Consent";
import { Frame, type Tone } from "./Frame";
import { useBridge } from "@/lib/bridge";
import { useHost } from "@/lib/strings";
import { listen, type Voice } from "@/lib/voice";

const RETRY_MS = 2000;
const FIRST_SHAPE = 1366 / 768; // a new screen's width / height (machine/service.py)
const HINT_MS = 2500;
const WORK_RATIO = 0.72; // height / width of this view while a person works in it; the screen follows

/** The server's `status` answer. */
export interface Status {
  state: "closed" | "starting" | "headless" | "screen";
  screen?: string;
  /** The number of the newest message that shows this desktop. */
  shown: number;
  /** The newest live picture. Selkies ends the others. */
  view?: string;
  guest: boolean;
  human: boolean;
  reason?: string;
  /** The person wants to show the agent how something is done. */
  teach: boolean;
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
  const record = useRef<HTMLButtonElement>(null);
  const opens = useRef(0); // counts openings and news: a status asked before the last one is older
  const area = useRef<HTMLDivElement>(null);
  const saved = useRef(""); // the recording that the agent has not heard of yet
  const [message, setMessage] = useState<number>(); // this message's number
  const [status, setStatus] = useState<Status | null>(null);
  const [lost, setLost] = useState(false);
  const [view, setView] = useState({ screen: "", url: "" });
  const [shape, setShape] = useState(FIRST_SHAPE);
  const [note, setNote] = useState<Note | null>(null);
  const [consent, setConsent] = useState(false);
  const [hint, setHint] = useState(false);
  const [pasting, setPasting] = useState(false);
  const [busy, setBusy] = useState<"" | "open" | "take" | "hand_back" | "back" | "record">("");

  /** Asks what the desktop is doing; false when it is worth asking again soon. */
  const refresh = useCallback(async () => {
    const before = opens.current;
    try {
      const now = await bridge.call<Status>("status");
      if (before === opens.current) setStatus(now);
      setLost(false);
      return now.state !== "starting";
    } catch {
      setLost(true);
      return false;
    }
  }, [bridge]);
  useEffect(() => {
    void bridge.opened.then((o) => setMessage(o.shown));
  }, [bridge]);

  // An open picture brings the news itself (below). Without one, this card asks once each time it comes
  // into sight, and again only when there was no answer: a chat holds many cards.
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout> | undefined;
    let asking = false;
    let ended = false;
    let seen = true;
    const ask = async () => {
      clearTimeout(timer);
      if (asking || ended || !seen || document.visibilityState !== "visible") return;
      asking = true;
      const answered = await refresh();
      asking = false;
      if (!answered && !ended) timer = setTimeout(ask, RETRY_MS);
    };
    const sight = new IntersectionObserver((entries) => {
      const before = seen;
      seen = entries[entries.length - 1].isIntersecting;
      if (seen && !before) void ask();
    });
    sight.observe(document.documentElement);
    document.addEventListener("visibilitychange", ask);
    void ask();
    return () => {
      ended = true;
      clearTimeout(timer);
      sight.disconnect();
      document.removeEventListener("visibilitychange", ask);
    };
  }, [refresh]);
  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      if (e.source !== live.current?.contentWindow || e.data?.type !== "aos-desktop-control:status") return;
      if (!e.data.status) return void refresh();
      opens.current++; // an answer still on its way is older
      setStatus(e.data.status);
      setLost(false);
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [refresh]);

  // Asks for an address of the live picture. It also opens the desktop when that is closed, so it
  // runs by itself only for a screen that is open already, and only in the newest message: an old message
  // in the chat opens nothing and takes the picture from no other.
  const open = useCallback(async () => {
    setBusy("open");
    try {
      const { url, status: now } = await bridge.call<{ url: string; status: Status }>("view_open");
      opens.current++;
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
  const newest = message === status?.shown;
  const mine = !!screen && screen === view.screen;
  const elsewhere = !!screen && (mine ? !!status?.view && !view.url.includes(status.view) : !newest);
  useEffect(() => {
    if (screen && !mine && newest) void open();
  }, [screen, mine, newest, open]);

  // A file the person downloads: this page's sandbox cannot save it (server/internal/view/page.js).
  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      if (e.source !== live.current?.contentWindow || e.data?.type !== "aos-desktop-control:file") return;
      if (String(e.data.url).startsWith(view.url)) void bridge.openLink(e.data.url).catch(() => {});
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  }, [bridge, view.url]);

  const yours = !!status?.human && !status.guest;
  const recording = !!status?.recording;
  const large = !elsewhere && !!status?.human && (!status.guest || recording);

  // A phone shows a desktop in a legible size only on its full screen.
  useEffect(() => {
    if (onPhone() && canFullscreen) void bridge.setDisplayMode(large ? "fullscreen" : "inline").catch(() => {});
  }, [bridge, large, canFullscreen]);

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

  /** Asks for control or gives it back; false when it did not work. */
  const control = async (what: "take" | "hand_back" | "back") => {
    setBusy(what);
    setNote(null);
    try {
      setStatus(await bridge.call<Status>("control", { do: what }));
      return true;
    } catch {
      setNote({ tone: "waiting", title: t.didNotWork });
      await refresh();
      return false;
    } finally {
      setBusy("");
    }
  };

  const take = async () => {
    if (!(await control("take"))) return;
    live.current?.focus();
  };

  // The server drops both clicks: they come before the control. A double-click later is the page's own.
  const watching = mine && !elsewhere && !busy && !!status && !status.human;
  useEffect(() => {
    const onMessage = (e: MessageEvent) => {
      if (!watching || e.source !== live.current?.contentWindow || e.data?.type !== "aos-desktop-control:click") return;
      setHint(e.data.count === 1);
      if (e.data.count === 2) void take();
    };
    window.addEventListener("message", onMessage);
    return () => window.removeEventListener("message", onMessage);
  });
  useEffect(() => {
    if (!hint) return;
    const id = setTimeout(() => setHint(false), HINT_MS);
    return () => clearTimeout(id);
  }, [hint]);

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

  const send = (text: string) => {
    setPasting(false);
    // The chat's sandbox can take this page's origin away, so there is none to name.
    live.current?.contentWindow?.postMessage({ type: "aos-desktop-control:paste", text }, "*");
  };
  /** A chat lets no view read the clipboard: then the person pastes into a field here. */
  const paste = async () => {
    const text = await navigator.clipboard?.readText().catch(() => "");
    if (text) send(text);
    else setPasting(true);
  };

  const handBack = async () => {
    if (recording && !(await stop())) return;
    // The screen keeps the shape it has now, whatever becomes of this view.
    const box = area.current?.getBoundingClientRect();
    if (box?.height) setShape(box.width / box.height);
    if (!(await control("hand_back"))) return;
    const message = [t.handBackMessage, saved.current].filter(Boolean).join("\n");
    saved.current = "";
    await tell(message, { tone: "quiet", title: t.handed, detail: bridge.link ? t.handedLink : t.handedDetail });
    // Back to the chat, where the agent answers.
    if (fullscreen) void bridge.setDisplayMode("inline").catch(() => {});
  };

  const shown = mine && !elsewhere;
  let says: Note & { time?: number };
  let actions: ReactNode = null;
  if (!status || busy === "open" || status.state === "starting" || (screen && !shown && !elsewhere && !note)) {
    says = { tone: "quiet", title: lost ? t.reconnecting : t.opening };
  } else if (lost && !shown) {
    // An open picture has its own connection, and Selkies says when that one is gone.
    says = { tone: "quiet", title: t.reconnecting };
  } else if (elsewhere) {
    says = note?.tone === "waiting" ? note : { tone: "quiet", title: t.elsewhere };
    actions = (
      <Button look="quiet" onClick={open}>
        {t.showHere}
      </Button>
    );
  } else if (!shown) {
    const closed = status.state === "closed";
    says = note?.tone === "waiting" ? note : { tone: "quiet", title: closed ? t.closed : t.headless, detail: closed ? t.closedDetail : undefined };
    actions = (
      <Button look="quiet" onClick={open}>
        {note?.tone === "waiting" ? t.tryAgain : closed ? t.openAgain : t.showScreen}
      </Button>
    );
  } else if (recording) {
    const told = note?.tone === "rec" ? note : undefined;
    const detail = told?.detail === t.noVoice ? t.noVoice : status.reason || told?.detail || t.recordingQuiet;
    says = { tone: "rec", title: told?.title ?? t.recording, detail, time: status.t };
    actions = (
      <Button look="rec" onClick={stop} disabled={!!busy}>
        <Square className="fill-current" />
        {busy ? t.saving : t.stop}
      </Button>
    );
  } else if (status.guest) {
    says = note ?? { tone: "quiet", title: t.ready, detail: t.readyDetail };
    actions = !consent && (
      <Button ref={record} look={note?.title === t.saved ? "quiet" : "primary"} onClick={() => setConsent(true)}>
        <Circle className="fill-current" />
        {note?.title === t.saved ? t.recordAgain : t.record}
      </Button>
    );
  } else if (yours) {
    says = note ?? { tone: "yours", title: t.yours, detail: status.reason || t.yoursDetail };
    actions = pasting ? (
      <PasteField onText={send} onClose={() => setPasting(false)} />
    ) : (
      !consent && (
        <>
          <Button onClick={handBack} disabled={!!busy} className="max-[479px]:min-w-0 max-[479px]:flex-1 max-[479px]:px-3">
            <span className="truncate">{t.handBack}</span>
          </Button>
          <Button look="tool" aria-label={t.back} title={t.back} onClick={() => control("back")} disabled={!!busy}>
            <ArrowLeft className="rtl:-scale-x-100" />
          </Button>
          <Button look="tool" aria-label={t.paste} title={t.paste} onClick={paste} disabled={!!busy} className="hidden pointer-coarse:inline-flex">
            <ClipboardPaste />
          </Button>
          {status.teach && (
            <Button ref={record} look="tool" aria-label={t.record} title={t.record} onClick={() => setConsent(true)} disabled={!!busy}>
              <Circle className="fill-current text-rec" />
            </Button>
          )}
        </>
      )
    );
  } else {
    const failed = note?.title === t.didNotWork;
    says = status.reason && !failed ? { tone: "waiting", title: t.asking, detail: status.reason } : (note ?? { tone: "quiet", title: t.watching });
    actions = (
      <Button look={status.reason ? "primary" : "quiet"} onClick={take} disabled={!!busy}>
        <Hand />
        {busy === "take" ? t.takingOver : t.takeOver}
      </Button>
    );
  }

  const notNow = () => {
    flushSync(() => setConsent(false));
    record.current?.focus();
  };
  const works = shown && status!.human;
  return (
    <Frame
      tone={says.tone}
      title={says.time === undefined ? says.title : <Elapsed title={says.title} ms={says.time} />}
      detail={says.detail}
      actions={actions}
      ratio={!shown && actions ? 0 : works ? WORK_RATIO : 1 / shape}
      touching={works && onPhone()}
      panel={
        consent && works && !recording ? (
          <Consent guest={status!.guest} voice={status!.voice} days={status!.keep_days} busy={!!busy} onStart={start} onCancel={notNow} />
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
          {hint && watching && (
            <p role="status" className="pointer-events-none absolute bottom-4 rounded-lg bg-foreground px-3 py-2 text-sm font-medium text-card">
              {t.doubleClick}
            </p>
          )}
        </div>
      )}
    </Frame>
  );
}

/** Takes the place of the buttons for one paste, or for a text typed here and sent with Enter. */
function PasteField({ onText, onClose }: { onText: (text: string) => void; onClose: () => void }) {
  const { t } = useHost();
  return (
    <form
      className="flex min-w-0 flex-1 gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        const text = String(new FormData(e.currentTarget).get("text"));
        if (text) onText(text);
      }}
    >
      <input
        name="text"
        autoFocus
        autoComplete="off"
        autoCapitalize="off"
        autoCorrect="off"
        spellCheck={false}
        dir="auto"
        enterKeyHint="send"
        aria-label={t.pasteHere}
        placeholder={t.pasteHere}
        onPaste={(e) => {
          e.preventDefault();
          const text = e.clipboardData.getData("text/plain");
          if (text) onText(text);
        }}
        onKeyDown={(e) => e.key === "Escape" && onClose()}
        className="h-9 min-w-0 flex-1 rounded-lg border bg-card px-3 text-base text-foreground outline-none placeholder:text-muted-foreground focus-visible:ring-2 focus-visible:ring-ring pointer-coarse:h-11"
      />
      <Button look="icon" aria-label={t.cancel} title={t.cancel} onClick={onClose}>
        <X />
      </Button>
    </form>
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
