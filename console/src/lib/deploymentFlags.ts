// deploymentFlags.ts — reads AOS deployment flags from <meta> tags rendered by
// the recorder at serve time. The placeholder __AOS_RETENTION_DAYS__ is
// string-replaced by the recorder before serving; it MUST survive the build
// verbatim in dist/index.html.

function getMeta(name: string): string | null {
  const el = document.querySelector<HTMLMetaElement>(`meta[name="${name}"]`);
  return el !== null ? el.content : null;
}

/**
 * Retention days as a string, or null when the tag is absent.
 * Callers treat null as "tag missing" (show generic retention text).
 */
export function getRetentionDays(): string | null {
  return getMeta("aos-retention-days");
}
