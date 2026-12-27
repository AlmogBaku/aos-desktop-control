// content.test.js — behavioural tests for content.js (API.md §5, §7)
// Loads redact.js + dom-accessibility-api.umd.js + content.js into a jsdom window
// with a fake browser stub. Drives recording mode via the onMessage listener seam.
// Requires: jsdom@^25 (devDependency), node:test, node:assert.
"use strict";
const { test } = require("node:test");
const assert = require("node:assert/strict");
const { JSDOM } = require("jsdom");
const fs = require("fs");
const path = require("path");

const EXT_DIR = path.resolve(__dirname, "..");
const REDACT_SRC = fs.readFileSync(path.join(EXT_DIR, "redact.js"), "utf-8");
const DAA_SRC = fs.readFileSync(path.join(EXT_DIR, "lib", "dom-accessibility-api.umd.js"), "utf-8");
const CONTENT_SRC = fs.readFileSync(path.join(EXT_DIR, "content.js"), "utf-8");

/**
 * Build a fresh jsdom window with the three scripts loaded.
 * @param {object} opts
 * @param {boolean} [opts.trustAll]  sets AOS_TEST_TRUST_ALL before loading content.js
 * @param {string}  [opts.html]      initial document body HTML
 */
function makeWindow({ trustAll = false, html = "" } = {}) {
  const messages = [];
  let contentOnMessage = null;

  const dom = new JSDOM(`<!DOCTYPE html><body>${html}</body>`, {
    url: "https://example.com/",
    runScripts: "dangerously",
  });
  const window = dom.window;

  // Fake browser stub: record every sendMessage payload; capture the onMessage listener.
  window.browser = {
    runtime: {
      sendMessage: (msg) => {
        if (msg && msg.kind === "dom") messages.push(msg);
        // mode? → reply not recording so the initial query does not auto-attach
        if (msg && msg.kind === "mode?") return Promise.resolve({ recording: false });
        return Promise.resolve(undefined);
      },
      onMessage: {
        addListener: (fn) => { contentOnMessage = fn; },
      },
    },
  };

  // jsdom 25 does not implement isContentEditable; polyfill it so content.js's
  // isValueBearing() check (el.isContentEditable === true) works correctly.
  Object.defineProperty(window.HTMLElement.prototype, "isContentEditable", {
    get() {
      const v = this.getAttribute("contenteditable");
      return v === "true" || v === ""; // "false" and absent → false
    },
    configurable: true,
  });

  // jsdom 25 does not expose CSS.escape in script execution context; polyfill it.
  // This matches the spec algorithm for identifiers (content.js uses it only for element id escaping).
  window.CSS = {
    escape: (val) => {
      const str = String(val);
      if (str === "") return "_";
      return str.replace(/[\0-\x1f\x7f]|^[0-9\-](?=[0-9\-]?)|\-(?=$)/g, (c) => {
        const code = c.charCodeAt(0);
        return "\\" + code.toString(16) + " ";
      }).replace(/([^a-zA-Z0-9\-_\u0080-￿])/g, "\\$1");
    },
  };

  // Inline-script helper: appending runs synchronously in jsdom.
  function loadScript(src) {
    const el = window.document.createElement("script");
    el.textContent = src;
    window.document.head.appendChild(el);
  }

  loadScript(REDACT_SRC);   // sets window.AosRedact
  loadScript(DAA_SRC);      // sets window.DomAccessibilityApi
  if (trustAll) window.AOS_TEST_TRUST_ALL = true;
  loadScript(CONTENT_SRC);  // reads AosRedact / DomAccessibilityApi / browser / AOS_TEST_TRUST_ALL

  function sendMode(recording) {
    if (contentOnMessage) contentOnMessage({ kind: "mode", recording });
  }

  return { window, dom, messages, sendMode };
}

// ─── isTrusted filter ──────────────────────────────────────────────────────

test("isTrusted filter — untrusted dispatchEvent click produces no record", () => {
  const { window, messages, sendMode } = makeWindow(); // TRUST_ALL unset
  const doc = window.document;
  const btn = doc.createElement("button");
  btn.textContent = "Click me";
  doc.body.appendChild(btn);

  sendMode(true); // record start
  // jsdom events always have isTrusted === false; without TRUST_ALL this must be dropped
  btn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.strictEqual(messages.length, 0, "untrusted click must produce no record");
});

test("isTrusted filter — TRUST_ALL allows synthetic event to produce a record", () => {
  const { window, messages, sendMode } = makeWindow({ trustAll: true });
  const doc = window.document;
  const btn = doc.createElement("button");
  btn.textContent = "Click me";
  doc.body.appendChild(btn);

  sendMode(true);
  btn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "TRUST_ALL + recording must produce a dom record");
  assert.strictEqual(messages[0].rec.action, "click");
});

// ─── idle listeners ────────────────────────────────────────────────────────

test("listeners absent before record start — events produce no records", () => {
  const { window, messages } = makeWindow({ trustAll: true });
  const doc = window.document;
  const btn = doc.createElement("button");
  btn.textContent = "Go";
  doc.body.appendChild(btn);

  // No sendMode(true) — recording is still false
  btn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.strictEqual(messages.length, 0, "no record before record start");
});

test("listeners absent after record stop — events produce no records", () => {
  const { window, messages, sendMode } = makeWindow({ trustAll: true });
  const doc = window.document;
  const btn = doc.createElement("button");
  btn.textContent = "Go";
  doc.body.appendChild(btn);

  sendMode(true);
  btn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
  const countAfterStart = messages.length;
  assert.ok(countAfterStart > 0, "sanity: should record while running");

  sendMode(false); // record stop → detach()
  const before = messages.length;
  btn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));
  assert.strictEqual(messages.length, before, "no new record after record stop");
});

// ─── el.text rules ─────────────────────────────────────────────────────────

test("el.text absent on INPUT element (editable tag)", () => {
  const { window, messages, sendMode } = makeWindow({ trustAll: true });
  const doc = window.document;
  const inp = doc.createElement("input");
  inp.type = "text";
  doc.body.appendChild(inp);

  sendMode(true);
  inp.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a click record");
  assert.strictEqual(messages[0].rec.el.text, undefined, "text must be absent on INPUT");
});

test("el.text absent on TEXTAREA element (editable tag)", () => {
  const { window, messages, sendMode } = makeWindow({ trustAll: true });
  const doc = window.document;
  const ta = doc.createElement("textarea");
  ta.textContent = "Draft text";
  doc.body.appendChild(ta);

  sendMode(true);
  ta.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a click record");
  assert.strictEqual(messages[0].rec.el.text, undefined, "text must be absent on TEXTAREA");
});

test("el.text absent on SELECT element (editable tag)", () => {
  const { window, messages, sendMode } = makeWindow({
    trustAll: true,
    html: '<select><option value="a">Alpha</option><option value="b">Beta</option></select>',
  });
  const doc = window.document;
  const sel = doc.querySelector("select");

  sendMode(true);
  sel.dispatchEvent(new window.Event("change", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a select record");
  assert.strictEqual(messages[0].rec.el.text, undefined, "text must be absent on SELECT");
});

test("el.text absent on contenteditable element (editable tag)", () => {
  const { window, messages, sendMode } = makeWindow({ trustAll: true });
  const doc = window.document;
  const div = doc.createElement("div");
  div.setAttribute("contenteditable", "true");
  div.textContent = "Editable content";
  doc.body.appendChild(div);

  sendMode(true);
  div.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a click record");
  assert.strictEqual(messages[0].rec.el.text, undefined, "text must be absent on contenteditable");
});

test("el.text absent on type action (even for elements with text content)", async () => {
  const { window, messages, sendMode } = makeWindow({ trustAll: true });
  const doc = window.document;
  const inp = doc.createElement("input");
  inp.type = "text";
  inp.value = "hello";
  doc.body.appendChild(inp);

  sendMode(true);
  inp.dispatchEvent(new window.InputEvent("input", { bubbles: true }));

  // Wait for the 400 ms debounce to fire
  await new Promise((resolve) => setTimeout(resolve, 450));

  const typeRecs = messages.filter((m) => m.rec && m.rec.action === "type");
  assert.ok(typeRecs.length > 0, "should emit a type record after debounce");
  assert.strictEqual(typeRecs[0].rec.el.text, undefined, "text must be absent on type action");
});

test("el.text present on non-editable button reached by key action", () => {
  const { window, messages, sendMode } = makeWindow({ trustAll: true });
  const doc = window.document;
  const btn = doc.createElement("button");
  btn.textContent = "Submit";
  doc.body.appendChild(btn);
  btn.focus(); // sets document.activeElement

  sendMode(true);
  doc.dispatchEvent(new window.KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true }));

  const keyRecs = messages.filter((m) => m.rec && m.rec.action === "key");
  assert.ok(keyRecs.length > 0, "should emit a key record");
  assert.ok(keyRecs[0].rec.el.text, "text must be present on button under key action");
  assert.ok(keyRecs[0].rec.el.text.includes("Submit"), "text should include button label");
});

// ─── select records carry option_index / option_count, never the option label ──

test("select record carries option_index and option_count, never the option label", () => {
  const { window, messages, sendMode } = makeWindow({
    trustAll: true,
    html: '<select><option value="1">Express Shipping</option><option value="2" selected>Ground Shipping</option></select>',
  });
  const doc = window.document;
  const sel = doc.querySelector("select");

  sendMode(true);
  sel.dispatchEvent(new window.Event("change", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a select record");
  const rec = messages[0].rec;
  assert.strictEqual(rec.action, "select");
  assert.strictEqual(typeof rec.option_index, "number", "option_index must be a number");
  assert.strictEqual(typeof rec.option_count, "number", "option_count must be a number");
  assert.strictEqual(rec.option_count, 2);
  // The option label must not appear anywhere in the record's el bundle
  const elJson = JSON.stringify(rec.el);
  assert.ok(!elJson.includes("Express"), "option label must not enter el bundle");
  assert.ok(!elJson.includes("Ground"), "option label must not enter el bundle");
});

// ─── DOM name tests ────────────────────────────────────────────────────────

test("DOM name: wrapping label with embedded select — control value excluded from name", () => {
  const { window, messages, sendMode } = makeWindow({
    trustAll: true,
    html: '<label>Shipping method <select><option selected>Express</option><option>Ground</option></select></label>',
  });
  const doc = window.document;
  const sel = doc.querySelector("select");

  sendMode(true);
  sel.dispatchEvent(new window.Event("change", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a select record");
  const name = messages[0].rec.el.name;
  assert.ok(name.includes("Shipping"), "label text should appear in name");
  assert.ok(!name.includes("Express"), "embedded control value must not enter name");
  assert.ok(!name.includes("Ground"), "embedded control value must not enter name");
});

test("DOM name: output aria-labelledby referent yields empty name", () => {
  const { window, messages, sendMode } = makeWindow({
    trustAll: true,
    html: '<output id="out">42</output><input type="text" id="inp" aria-labelledby="out">',
  });
  const doc = window.document;
  const inp = doc.getElementById("inp");

  sendMode(true);
  inp.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a click record");
  assert.strictEqual(messages[0].rec.el.name, "", "output referent must yield empty name");
});

test("DOM name: contenteditable aria-labelledby referent yields empty name", () => {
  const { window, messages, sendMode } = makeWindow({
    trustAll: true,
    html: '<div id="lbl" contenteditable="true">Current value</div><input type="text" id="inp" aria-labelledby="lbl">',
  });
  const doc = window.document;
  const inp = doc.getElementById("inp");

  sendMode(true);
  inp.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a click record");
  assert.strictEqual(messages[0].rec.el.name, "", "contenteditable referent must yield empty name");
});

test("DOM name: APG self-labelled combobox — self-reference ignored, external label used", () => {
  const { window, messages, sendMode } = makeWindow({
    trustAll: true,
    html: '<div id="combo" role="combobox" aria-labelledby="combo ext-lbl">selected value</div><div id="ext-lbl">Fruit picker</div>',
  });
  const doc = window.document;
  const combo = doc.getElementById("combo");

  sendMode(true);
  combo.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a click record");
  const name = messages[0].rec.el.name;
  assert.ok(name.includes("Fruit picker"), "external label should be used");
  assert.ok(!name.includes("selected value"), "self-referent text must not enter name");
});

test("DOM name: aria-haspopup=listbox button yields no text field", () => {
  const { window, messages, sendMode } = makeWindow({
    trustAll: true,
    html: '<button aria-haspopup="listbox">Sort: <span>Date modified</span></button>',
  });
  const doc = window.document;
  const btn = doc.querySelector("button");

  sendMode(true);
  btn.dispatchEvent(new window.MouseEvent("click", { bubbles: true }));

  assert.ok(messages.length > 0, "should emit a click record");
  assert.strictEqual(messages[0].rec.el.text, undefined, "value-bearing haspopup=listbox button must have no text field");
});

console.log("content.test.js: all tests queued");
