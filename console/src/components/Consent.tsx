import { useEffect, useRef, useState } from "react";
import { Button } from "@/components/ui/button";
import { useHost } from "@/lib/strings";

interface ConsentProps {
  guest: boolean;
  /** The service that turns speech into text; none: no voice. */
  voice?: string;
  days: number;
  busy: boolean;
  onStart: (withVoice: boolean) => void;
  onCancel: () => void;
}

/** What a recording holds and who reads it, before anything is recorded. */
export function Consent({ guest, voice, days, busy, onStart, onCancel }: ConsentProps) {
  const { t } = useHost();
  const heading = useRef<HTMLHeadingElement>(null);
  const [talk, setTalk] = useState(true);
  useEffect(() => heading.current?.focus(), []);
  return (
    <section aria-labelledby="consent">
      <h2 ref={heading} id="consent" tabIndex={-1} className="text-base font-semibold outline-none">
        {t.consent}
      </h2>
      <ul className="mt-3 list-disc space-y-1.5 ps-4 leading-5 marker:text-muted-foreground">
        <li>{t.consentRecorded}</li>
        <li>{guest ? t.consentTypedGuest : t.consentTyped}</li>
        <li>
          {guest ? t.consentReaderGuest : t.consentReader} {t.consentKept(days)}
        </li>
      </ul>
      {voice && (
        <label className="mt-4 flex cursor-pointer items-start gap-2.5 leading-5">
          <input type="checkbox" checked={talk} onChange={(e) => setTalk(e.target.checked)} className="mt-0.5 size-4 accent-primary" />
          <span>
            {t.voice}
            <span className="block text-muted-foreground">{t.voiceDetail(voice === "api.openai.com" ? "OpenAI" : voice)}</span>
          </span>
        </label>
      )}
      <div className="mt-5 flex flex-wrap gap-2">
        <Button onClick={() => onStart(!!voice && talk)} disabled={busy}>
          {t.start}
        </Button>
        <Button look="quiet" onClick={onCancel} disabled={busy}>
          {t.notNow}
        </Button>
      </div>
    </section>
  );
}
