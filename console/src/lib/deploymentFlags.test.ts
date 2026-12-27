import { describe, it, expect, beforeEach } from "vitest";
import { getRetentionDays } from "./deploymentFlags";

// ── Helpers ───────────────────────────────────────────────────────────────

function setMeta(name: string, content: string): void {
  let el = document.querySelector<HTMLMetaElement>(`meta[name="${name}"]`);
  if (!el) {
    el = document.createElement("meta");
    el.name = name;
    document.head.appendChild(el);
  }
  el.content = content;
}

function removeMeta(name: string): void {
  document.querySelector(`meta[name="${name}"]`)?.remove();
}

const AOS_METAS = ["aos-retention-days"] as const;

// ── Tests ─────────────────────────────────────────────────────────────────

describe("deploymentFlags", () => {
  beforeEach(() => {
    AOS_METAS.forEach(removeMeta);
  });

  describe("getRetentionDays", () => {
    it("returns null when meta is absent", () => {
      expect(getRetentionDays()).toBeNull();
    });

    it("returns the meta content as a string when present", () => {
      setMeta("aos-retention-days", "30");
      expect(getRetentionDays()).toBe("30");
    });

    it("returns the string as-is (no coercion)", () => {
      setMeta("aos-retention-days", "14");
      expect(getRetentionDays()).toBe("14");
    });
  });
});
