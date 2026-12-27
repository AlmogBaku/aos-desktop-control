/* aos-desktop recorder — shared redaction rules (API.md §7). Loaded in the content script and the background.
 * Every function is pure. Vector file: ../../vectors/redact.json (the server and desktopctl test it too). */
(function (root) {
  "use strict";
  const SCHEMA_VERSION = 1;
  const CAP = 80;

  // Sensitivity predicate — the shelved webtrace masking.py set.
  const CRED_AUTOCOMPLETE = new Set(["current-password", "new-password", "one-time-code"]);
  // Tested on a NORMALISED key: lowercased, [\s_-]+ → one space, then again with separators removed,
  // so `api_key`, `apiKey`, `credit-card`, `cardNumber` all match.
  // Tested on the NORMALISED key only (camelCase split, lowercased, [\s_-]+ → one space; no second pass with
  // separators removed); short tokens are word-anchored so `business_name` and `spot_price` stay non-sensitive.
  const CRED_LABEL = /(passw|passphrase|passcode|\bpass\b|\bpwd\b|\bpin\b|secret|token|bearer|\bauth\b|authorization|csrf|session ?id|signature|\botp\b|\bone ?time\b|\b2fa\b|\bmfa\b|verification ?code|\bssn\b|social ?security|credit ?card|card ?number|\bcvv\b|\bcvc\b|\biban\b|routing|account ?number|api ?key|private ?key)/;
  function normalizeKey(k) {
    return String(k == null ? "" : k).replace(/([a-z])([A-Z])/g, "$1 $2").toLowerCase().replace(/[\s_-]+/g, " ").trim();
  }
  function isSensitiveKey(k) { return CRED_LABEL.test(normalizeKey(k)); }
  function isSensitiveField(el, labelText) {
    if (!el || !el.getAttribute) return false;
    const type = (el.getAttribute("type") || "").toLowerCase();
    if (type === "password") return true;
    const ac = (el.getAttribute("autocomplete") || "").toLowerCase();
    if (CRED_AUTOCOMPLETE.has(ac) || ac.startsWith("cc-")) return true;
    const probe = [el.getAttribute("name"), el.getAttribute("id"), el.getAttribute("placeholder"),
      el.getAttribute("aria-label"), el.getAttribute("title"), labelText].filter(Boolean).join(" ");
    return isSensitiveKey(probe);
  }

  // Page-derived strings: ≤ 80 printable chars, no newlines/controls, collapsed whitespace.
  function capText(s) {
    if (s == null) return "";
    let t = String(s).replace(/[\u0000-\u001f\u007f-\u009f\u00a0\p{Cf}]+/gu, " ").replace(/\s+/g, " ").trim();
    const cps = Array.from(t);
    if (cps.length > CAP) t = cps.slice(0, CAP - 1).join("") + "…";
    return t;
  }

  // URL type: scheme + host + path with high-entropy / all-digit segments → {id}; query NAMES only; fragment dropped.
  // ≥16 chars with ≥3 digits, or hex-only ≥16, or ≥24 opaque chars — a long word with one trailing digit is not an id.
  const HEX_OR_B64 = /^(?=(?:.*\d){3})[A-Za-z0-9_-]{16,}$|^[0-9a-f]{16,}$|^[0-9A-Fa-f-]{32,}$|^[A-Za-z0-9_-]{24,}$/;
  const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
  // One opaque-token rule for path segments, query names, element ids and test hooks.
  function reduceToken(seg) {
    if (!seg) return seg;
    if (seg.includes(";")) return reduceToken(seg.split(";")[0]) + ";{id}";   // "name;jsessionid=…" style
    if (/^\d+$/.test(seg) || UUID.test(seg) || HEX_OR_B64.test(seg)) return "{id}";
    if (seg.includes("%") || seg.includes("@")) return "{id}";                 // encoded or address-like
    seg = seg.replace(/\d{4,}/g, "{n}");                                       // embedded numeric ids: user-12345 → user-{n}
    return seg.length > CAP ? seg.slice(0, CAP) : seg;
  }
  function reduceUrl(raw) {
    if (!raw) return null;
    let u;
    try { u = new URL(raw); } catch (_) { return { scheme: "invalid" }; }
    if (u.protocol === "about:" || u.protocol === "moz-extension:" || u.protocol === "data:" || u.protocol === "blob:") {
      return { scheme: u.protocol.replace(":", ""), host: "", path: "", query: [] };
    }
    const path = u.pathname.split("/").map(reduceToken).join("/");
    const query = [];
    u.searchParams.forEach((_v, k) => { const rk = reduceToken(k); if (!query.includes(rk)) query.push(rk); });   // userinfo is dropped by URL.host
    return { scheme: u.protocol.replace(":", ""), host: u.host, path, query };
  }
  function urlString(r) {
    if (!r) return "";
    if (!r.host) return r.scheme + ":";
    return r.scheme + "://" + r.host + r.path + (r.query.length ? "?" + r.query.map(k => k + "=…").join("&") : "");
  }

  // Body reducer: JSON → key skeleton; form → field names; else size+type. Never values.
  const KEY = /^[A-Za-z_$][A-Za-z0-9_$-]{0,63}$/;
  const MAX_DEPTH = 8, MAX_KEYS = 64;
  function skeleton(v, depth) {
    if (depth >= MAX_DEPTH) return "…";   // objects nested deeper than 8 levels collapse
    if (v === null) return "null";
    if (Array.isArray(v)) {
      if (!v.length) return [];
      // union schema of the first few elements
      const u = {}; let scalar = null;
      for (const item of v.slice(0, 8)) {
        const s = skeleton(item, depth + 1);
        if (typeof s === "string") scalar = s; else if (s && typeof s === "object" && !Array.isArray(s)) Object.assign(u, s);
      }
      return [Object.keys(u).length ? u : (scalar || "…")];
    }
    if (typeof v === "object") {
      const out = {}; let n = 0;
      for (const k of Object.keys(v)) {
        if (n++ >= MAX_KEYS) { out["…"] = "…"; break; }
        if (isSensitiveKey(k)) continue;                    // dropped in every mode
        const kk = KEY.test(k) ? k : "<dynamic-key>";
        out[kk] = skeleton(v[k], depth + 1);
      }
      return out;
    }
    return typeof v; // "string" | "number" | "boolean"
  }
  function reduceJsonText(text) {
    try { return { kind: "json", shape: skeleton(JSON.parse(text), 0) }; }
    catch (_) { return { kind: "json", shape: "unparsable", size: text.length }; }
  }
  function reduceFormData(formData) { // webRequest requestBody.formData: {name: [values]}
    return { kind: "form", fields: Object.keys(formData || {}).filter(k => !isSensitiveKey(k)).map(k => KEY.test(k) ? k : "<dynamic-key>") };
  }
  const BODY_TYPES = ["application/json", "application/x-www-form-urlencoded", "multipart/form-data", "text/plain"];
  function bodyTypeAllowed(ct) { ct = (ct || "").toLowerCase(); return BODY_TYPES.some(t => ct.startsWith(t)) || /\+json/.test(ct); }

  // Header names only (lowercased, deduped, capped list).
  function headerNames(headers) {
    const s = new Set(); for (const h of headers || []) s.add(String(h.name || "").toLowerCase());
    return Array.from(s).slice(0, 64);
  }

  const api = { SCHEMA_VERSION, CAP, isSensitiveField, isSensitiveKey, normalizeKey, capText, reduceToken, reduceUrl, urlString, skeleton, reduceJsonText, reduceFormData, bodyTypeAllowed, headerNames };
  root.AosRedact = api;
  if (typeof module !== "undefined" && module.exports) module.exports = api;
})(typeof globalThis !== "undefined" ? globalThis : this);
