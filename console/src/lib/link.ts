import type { Bridge, Opened } from "./bridge";

/** new: nobody pressed Continue yet. taken: somebody did, in another browser. lost: no answer. */
export type Entry = Omit<Opened, "handle"> | "new" | "taken" | "ended" | "lost";

/** Asks whether this browser may use the link; claim makes it the only one that may. */
export async function enter(claim: boolean): Promise<Entry> {
  try {
    const r = await fetch("link", { method: claim ? "POST" : "GET" });
    if (r.ok) return await r.json();
    return r.status === 401 ? "new" : r.status === 403 ? "taken" : r.status === 404 ? "ended" : "lost";
  } catch {
    return "lost";
  }
}

/** The same view without a chat: the server behind the link answers what the chat would pass on. */
export function linkBridge(opened: Omit<Opened, "handle">): Bridge {
  return {
    link: true,
    opened: Promise.resolve({ handle: "", ...opened }), // the link stands for the handle
    call: async <T>(tool: string, args = {}) => {
      const r = await fetch(`call/${tool}`, { method: "POST", body: JSON.stringify(args) });
      const answer = await r.json().catch(() => null);
      if (!r.ok) throw new Error(answer?.error ?? `${tool} failed`);
      return answer as T;
    },
    say: async () => {},
    openLink: async (url) => {
      const a = document.createElement("a");
      a.href = url;
      a.download = "";
      a.click();
    },
    setDisplayMode: async () => {},
    setHeight: () => {},
    context: () => ({ locale: navigator.language }),
    onContext: () => () => {},
  };
}
