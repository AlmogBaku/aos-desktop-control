/* aos-desktop-control recorder — content script (D2/D9). Runs in every frame at document_start.
 * Structure after openadapt's legacy content.js (see THIRD_PARTY.md): the background switches the mode,
 * listeners are capturing-phase with a per-event debounce, one sendMessage seam. Payload is ours:
 * the element identity bundle — never a value, never the page's HTML, never a DOM mutation. */
(function () {
  "use strict";
  const R = globalThis.AosRedact;
  const A11Y = globalThis.DomAccessibilityApi;
  // Test seam: content scripts run in an isolated world, so page JS cannot set this global.
  // Tests set it before loading the script; production always has it unset (=== false).
  const TRUST_ALL = globalThis.AOS_TEST_TRUST_ALL === true;
  let recording = false;
  let attached = false;
  const inputTimers = new WeakMap();
  const INPUT_DEBOUNCE_MS = 400;
  const KEYS_OF_INTEREST = new Set(["Enter", "Tab", "Escape"]);

  const IMPLICIT_ROLE = { A: "link", BUTTON: "button", SELECT: "combobox", TEXTAREA: "textbox", IMG: "img", H1: "heading", H2: "heading", H3: "heading", H4: "heading", H5: "heading", H6: "heading", NAV: "navigation", MAIN: "main", FORM: "form", TABLE: "table", TR: "row", TD: "cell", TH: "columnheader", LI: "listitem", UL: "list", OL: "list", OPTION: "option", DIALOG: "dialog", SUMMARY: "button", LABEL: "label" };
  const INPUT_ROLE = { checkbox: "checkbox", radio: "radio", range: "slider", button: "button", submit: "button", reset: "button", image: "button", search: "searchbox", number: "spinbutton", email: "textbox", tel: "textbox", url: "textbox", text: "textbox", password: "textbox", date: "textbox", time: "textbox", file: "button" };

  function roleOf(el) {
    try { const r = A11Y && A11Y.getRole ? A11Y.getRole(el) : null; if (r) return r; } catch (_) {}
    const explicit = el.getAttribute && el.getAttribute("role");
    if (explicit) return explicit.split(/\s+/)[0].toLowerCase();
    if (el.tagName === "INPUT") return INPUT_ROLE[(el.getAttribute("type") || "text").toLowerCase()] || "textbox";
    return IMPLICIT_ROLE[el.tagName] || (el.isContentEditable ? "textbox" : "generic");
  }
  // Text of a node with every value-bearing descendant skipped (inputs, selects, outputs, editors) — SEC-API-18.
  const VALUE_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT", "OUTPUT", "METER", "PROGRESS", "SCRIPT", "STYLE"]);
  // Widgets that display a value by ROLE rather than by tag (APG combobox, custom listboxes, sliders…) — SEC-API-24.
  const VALUE_ROLES = new Set(["textbox", "searchbox", "combobox", "listbox", "option", "spinbutton", "slider", "meter", "progressbar", "menuitem", "menuitemradio", "menuitemcheckbox"]);
  function isValueBearing(el) {
    if (VALUE_TAGS.has(el.tagName) || el.isContentEditable === true) return true;
    const role = (el.getAttribute("role") || "").split(/\s+/)[0].toLowerCase();
    if (VALUE_ROLES.has(role)) return true;
    return (el.getAttribute("aria-haspopup") || "").toLowerCase() === "listbox";
  }
  function textWithoutControls(node) {
    let out = "", budget = 4096;
    const walk = (n) => {
      for (const c of n.childNodes) {
        if (budget <= 0) return;
        if (c.nodeType === 3) { out += c.nodeValue.slice(0, budget); budget -= c.nodeValue.length; }
        else if (c.nodeType === 1 && !isValueBearing(c)) walk(c);
      }
    };
    if (node && node.nodeType === 1 && !isValueBearing(node)) walk(node);
    return out;
  }
  function labelOf(el) {
    let l = null;
    if (el.labels && el.labels.length) l = el.labels[0];
    else if (el.id) l = document.querySelector(`label[for="${CSS.escape(el.id)}"]`);
    if (!l && el.closest) l = el.closest("label");
    return l ? textWithoutControls(l) : "";
  }
  // Accessible name under the rule in API.md §5: never from content unless the role names a control.
  function nameOf(el, textAllowed, label) {
    const al = el.getAttribute("aria-label"); if (al) return al;
    const lb = el.getAttribute("aria-labelledby");
    if (lb) return lb.split(/\s+/).map(id => { const r = document.getElementById(id); return r && r !== el && !r.contains(el) ? textWithoutControls(r) : ""; }).join(" ");
    if (label) return label;
    const t = el.getAttribute("title"); if (t) return t;
    if (isEditable(el)) return el.getAttribute("placeholder") || "";
    return textAllowed ? textWithoutControls(el) : "";
  }
  function optionPosition(el) {
    const box = el.closest && el.closest('[role="listbox"], select, [role="menu"], [role="menubar"]');
    if (!box) return {};
    const opts = Array.from(box.querySelectorAll('[role="option"], option, [role="menuitem"], [role="menuitemradio"], [role="menuitemcheckbox"]'));
    return { option_index: opts.indexOf(el), option_count: opts.length };
  }
  const TEST_HOOKS = ["data-testid", "data-test", "data-test-id", "data-cy", "data-qa", "data-automation-id"];
  // `text` is a label, never a value: only for non-editable elements whose role names a control (SEC-API-1).
  const TEXT_ROLES = new Set(["button", "link", "tab", "checkbox", "radio", "switch", "heading", "columnheader"]);   // rowheader is a row's key = a value
  const CHOICE_ROLES = new Set(["option", "menuitem", "menuitemradio", "menuitemcheckbox"]);   // labels are values (SEC-API-19)
  const EDITABLE_TAGS = new Set(["INPUT", "TEXTAREA", "SELECT"]);
  function isEditable(el) { return EDITABLE_TAGS.has(el.tagName) || el.isContentEditable === true; }
  function bundle(el, action) {
    if (!(el instanceof Element)) el = document.activeElement || document.body;
    if (!el) return null;
    const rect = el.getBoundingClientRect ? el.getBoundingClientRect() : null;
    const hooks = {}; for (const h of TEST_HOOKS) { const v = el.getAttribute(h); if (v) hooks[h] = R.capText(R.reduceToken(v)); }
    const rawLabel = labelOf(el);
    const label = R.capText(rawLabel);
    const role = R.capText(roleOf(el));
    const textAllowed = !isEditable(el) && TEXT_ROLES.has(role) && action !== "type";   // a button reached by keyboard is still labelled by its text
    const rawName = nameOf(el, textAllowed, rawLabel);
    const sensitive = R.isSensitiveField(el, rawLabel + " " + rawName);   // uncapped inputs, once (SEC-API-26)
    const b = {
      role, name: R.capText(rawName), tag: R.capText(el.tagName.toLowerCase()),
      id: R.capText(R.reduceToken(el.id || "")), attr_name: R.capText(el.getAttribute("name") || ""), type: R.capText(el.getAttribute("type") || ""),
      hooks, label, href: el.href ? R.urlString(R.reduceUrl(el.href)) : "",
      box: rect ? [Math.round(rect.left), Math.round(rect.top), Math.round(rect.width), Math.round(rect.height)] : null,
      sensitive,
    };
    if (!sensitive) {                                             // sensitive ⇒ these fields are OMITTED, not empty
      const ph = el.getAttribute("placeholder"); if (ph) b.placeholder = R.capText(ph);
      if (textAllowed) { const tx = R.capText(textWithoutControls(el)); if (tx) b.text = tx; }
    }
    if (CHOICE_ROLES.has(role)) Object.assign(b, optionPosition(el));
    return b;
  }
  function pageInfo() {
    const top = window === window.top;
    return { top, url: R.urlString(R.reduceUrl(location.href)), title: top ? R.capText(document.title) : "" };
  }
  function emit(action, el, extra) {
    if (!recording) return;
    const rec = Object.assign({ v: R.SCHEMA_VERSION, layer: "dom", t_browser: Date.now(), action, page: pageInfo(), el: bundle(el, action) }, extra || {});
    try { browser.runtime.sendMessage({ kind: "dom", rec }); } catch (_) { /* extension unloaded */ }
  }

  // --- listeners (capturing phase; trusted only) ---
  function onClick(e) {
    if (!e.isTrusted && !TRUST_ALL) return;
    emit("click", e.target, { button: e.button, x: e.clientX, y: e.clientY, sx: e.screenX, sy: e.screenY, dpr: window.devicePixelRatio });
  }
  function onInput(e) {
    if (!e.isTrusted && !TRUST_ALL) return;
    const el = e.target; if (!(el instanceof Element)) return;
    clearTimeout(inputTimers.get(el));
    inputTimers.set(el, setTimeout(() => {
      const rawLabel = labelOf(el);
      const sensitive = R.isSensitiveField(el, rawLabel + " " + nameOf(el, false, rawLabel));
      const extra = { kind: R.capText((el.getAttribute("type") || (el.isContentEditable ? "contenteditable" : el.tagName.toLowerCase())).toLowerCase()) };
      if (!sensitive) { const len = typeof el.value === "string" ? el.value.length : (el.isContentEditable ? (el.textContent || "").length : undefined); if (len !== undefined) extra.value_len = len; }
      emit("type", el, extra);
    }, INPUT_DEBOUNCE_MS));
  }
  function onChange(e) {
    if (!e.isTrusted && !TRUST_ALL) return;
    const el = e.target; if (!(el instanceof Element)) return;
    if (el.tagName === "SELECT") {
      emit("select", el, { option_index: el.selectedIndex, option_count: el.options ? el.options.length : undefined });
    } else if (el.type === "checkbox" || el.type === "radio") {
      emit("toggle", el, { checked: !!el.checked });
    }
  }
  function onSubmit(e) { if (e.isTrusted || TRUST_ALL) emit("submit", e.target, {}); }
  function onKeydown(e) {
    if ((!e.isTrusted && !TRUST_ALL) || !KEYS_OF_INTEREST.has(e.key)) return;
    emit("key", document.activeElement, { key: e.key, ctrl: e.ctrlKey, alt: e.altKey, shift: e.shiftKey, meta: e.metaKey });
  }
  const L = [["click", onClick], ["input", onInput], ["change", onChange], ["submit", onSubmit], ["keydown", onKeydown]];
  function attach() { if (attached) return; for (const [t, f] of L) document.addEventListener(t, f, true); attached = true; }
  function detach() { if (!attached) return; for (const [t, f] of L) document.removeEventListener(t, f, true); attached = false; }

  // --- mode from the background (which learns it from the server) ---
  browser.runtime.onMessage.addListener((msg) => {
    if (!msg || msg.kind !== "mode") return;
    recording = msg.recording === true;
    if (recording) attach(); else detach();
  });
  try { browser.runtime.sendMessage({ kind: "mode?" }).then((m) => { if (m && m.recording) { recording = true; attach(); } }).catch(() => {}); } catch (_) {}
})();
