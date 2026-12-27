import { useRef } from "react";
import { Keyboard } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useHost } from "@/lib/strings";

const KEYS = ["Enter", "Backspace", "Tab"];

/** On a phone the keyboard opens only for a text field, and its letters arrive as text, not as keys. */
export function TouchKeys({ onText, onKey }: { onText: (text: string) => void; onKey: (key: string) => void }) {
  const { t } = useHost();
  const field = useRef<HTMLTextAreaElement>(null);
  return (
    <>
      <textarea
        ref={field}
        aria-label={t.typeHere}
        tabIndex={-1}
        autoCapitalize="off"
        autoComplete="off"
        autoCorrect="off"
        spellCheck={false}
        className="pointer-events-none fixed bottom-0 left-0 size-px resize-none text-base opacity-0"
        onInput={(e) => {
          const text = e.currentTarget.value;
          e.currentTarget.value = "";
          if (text) onText(text);
        }}
        onKeyDown={(e) => {
          if (!KEYS.includes(e.key)) return;
          e.preventDefault();
          onKey(e.key);
        }}
      />
      <Button look="icon" aria-label={t.keyboard} title={t.keyboard} className="pointer-fine:hidden" onClick={() => field.current?.focus()}>
        <Keyboard />
      </Button>
    </>
  );
}
