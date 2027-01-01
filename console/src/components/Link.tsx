import { useEffect, useMemo, useState } from "react";
import { Button } from "@/components/ui/button";
import { Screen } from "./Screen";
import { BridgeContext, setLanguage } from "@/lib/bridge";
import { enter, linkBridge, type Entry } from "@/lib/link";
import { stringsFor } from "@/lib/strings";

/**
 * The view as a page of its own. A chat may open the address by itself for a preview, so the link
 * is bound to this browser only when a person presses Continue.
 */
export function Link() {
  const t = stringsFor(navigator.language);
  const [entry, setEntry] = useState<Entry>();
  useEffect(() => {
    setLanguage(navigator.language);
    void enter(false).then(setEntry);
  }, []);
  const bridge = useMemo(() => (typeof entry === "object" ? linkBridge(entry) : null), [entry]);
  if (bridge) {
    return (
      <BridgeContext.Provider value={bridge}>
        <Screen />
      </BridgeContext.Provider>
    );
  }
  if (!entry) return null;
  const over = entry === "taken" || entry === "ended";
  return (
    <main className="grid h-dvh place-items-center bg-card p-6 text-center">
      <div className="grid max-w-sm justify-items-center gap-4">
        <h1 className="text-lg font-semibold text-balance">
          {entry === "taken" ? t.linkTaken : entry === "ended" ? t.linkEnded : entry === "lost" ? t.didNotWork : t.linkTitle}
        </h1>
        <p className="text-sm text-pretty text-muted-foreground">{over ? t.linkNew : t.linkDetail}</p>
        {!over && <Button onClick={() => void enter(true).then(setEntry)}>{t.linkContinue}</Button>}
      </div>
    </main>
  );
}
