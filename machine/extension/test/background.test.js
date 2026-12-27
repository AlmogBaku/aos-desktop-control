// background.test.js — behavioural tests for background.js (API.md §5, §7)
// Loads background.js into a VM context with a fake browser stub.
// Drives the protocol via the native port's onMessage listener seam.
// Requires: node:test, node:assert, node:vm.
"use strict";
const { test } = require("node:test");
const assert = require("node:assert/strict");
const vm = require("vm");
const fs = require("fs");
const path = require("path");

const EXT_DIR = path.resolve(__dirname, "..");
// Load AosRedact into the current Node process (CJS export sets globalThis.AosRedact too).
const R = require(path.join(EXT_DIR, "redact.js"));
const BG_SRC = fs.readFileSync(path.join(EXT_DIR, "background.js"), "utf-8");

/**
 * Build a fresh VM context with background.js loaded.
 * Returns helpers to drive the fake protocol and inspect behaviour.
 */
function makeBackground() {
  const portMessages = [];
  let portOnMessage = null;
  // eslint-disable-next-line no-unused-vars
  let portOnDisconnect = null;

  // Per-event addListener / removeListener counters and last registered listener fn.
  const addCounts = {};
  const removeCounts = {};
  const listeners = {};

  let currentFilter = null;

  function makeEvent(name) {
    return {
      addListener: (fn /*, ...extra */) => {
        addCounts[name] = (addCounts[name] || 0) + 1;
        listeners[name] = fn; // always keep last fn so tests can fire events post-stop
      },
      removeListener: (/* fn */) => {
        removeCounts[name] = (removeCounts[name] || 0) + 1;
        // Do not clear listeners[name]: tests need it for "post-stop" fire simulation.
      },
    };
  }

  const browser = {
    webRequest: {
      onBeforeRequest: makeEvent("onBeforeRequest"),
      onSendHeaders: makeEvent("onSendHeaders"),
      onHeadersReceived: makeEvent("onHeadersReceived"),
      onBeforeRedirect: makeEvent("onBeforeRedirect"),
      onCompleted: makeEvent("onCompleted"),
      onErrorOccurred: makeEvent("onErrorOccurred"),
      filterResponseData: (/* requestId */) => {
        const f = {
          written: [],
          disconnected: false,
          closed: false,
          ondata: null,
          onstop: null,
          onerror: null,
          write: (data) => f.written.push(data),
          disconnect: () => { f.disconnected = true; },
          close: () => { f.closed = true; },
        };
        currentFilter = f;
        return f;
      },
    },
    webNavigation: {
      onCommitted: makeEvent("onCommitted"),
      onHistoryStateUpdated: makeEvent("onHistoryStateUpdated"),
    },
    windows: { onCreated: makeEvent("windowCreated") },
    tabs: {
      onRemoved: makeEvent("tabRemoved"),
      query: () => Promise.resolve([]),
      sendMessage: () => Promise.resolve(),
    },
    runtime: {
      connectNative: () => ({
        onMessage: { addListener: (fn) => { portOnMessage = fn; } },
        onDisconnect: { addListener: (fn) => { portOnDisconnect = fn; } },
        postMessage: (msg) => portMessages.push(msg),
      }),
      onMessage: { addListener: () => {} },
    },
  };

  // VM sandbox: provide globalThis-level bindings the script depends on.
  const sandbox = Object.assign(Object.create(null), {
    AosRedact: R,       // background.js reads globalThis.AosRedact
    browser,
    TextDecoder,        // used in concat decode
    Uint8Array,
    Promise,
    Map,
    Set,
    Array,
    Object,
    String,
    Number,
    Boolean,
    Date,
    parseInt,
    isNaN,
    NaN,
    setTimeout: () => {}, // suppress 2 s reconnect timer
    clearTimeout: () => {},
  });

  const ctx = vm.createContext(sandbox);
  vm.runInContext(BG_SRC, ctx);
  // connect() was called at end of IIFE → portOnMessage is now set.

  function start(nonce = "test-nonce") {
    portOnMessage({ cmd: "record start", nonce, t0: Date.now() });
  }
  function stop() {
    portOnMessage({ cmd: "record stop" });
  }

  /**
   * Simulate a full request up to onHeadersReceived (which creates the filter).
   * Returns the onHeadersReceived return value (must be {}).
   */
  function beginRequest(reqId = "req1", contentType = "application/json") {
    listeners.onBeforeRequest({
      requestId: reqId, method: "GET", type: "xmlhttprequest",
      url: "https://example.com/api/data", timeStamp: Date.now(),
      tabId: 1, frameId: 0, originUrl: "https://example.com/",
    });
    listeners.onSendHeaders({
      requestId: reqId,
      requestHeaders: [{ name: "Accept", value: "*/*" }],
      tabId: 1, frameId: 0,
    });
    const ret = listeners.onHeadersReceived({
      requestId: reqId, statusCode: 200, type: "xmlhttprequest",
      responseHeaders: [{ name: "content-type", value: contentType }],
      tabId: 1, frameId: 0, timeStamp: Date.now(),
    });
    return ret; // must be {}
  }

  function completeRequest(reqId = "req1") {
    listeners.onCompleted({
      requestId: reqId, timeStamp: Date.now(), statusCode: 200, tabId: 1, frameId: 0,
    });
  }

  return {
    portMessages,
    addCounts,
    removeCounts,
    listeners,
    getFilter: () => currentFilter,
    start,
    stop,
    beginRequest,
    completeRequest,
  };
}

// ─── listener lifecycle ────────────────────────────────────────────────────

test("no webRequest/webNavigation listeners registered before record start", () => {
  const { addCounts } = makeBackground();
  // background.js runs connect() at load, but attach() is only called on 'record start'
  const names = [
    "onBeforeRequest", "onSendHeaders", "onHeadersReceived",
    "onBeforeRedirect", "onCompleted", "onErrorOccurred",
    "onCommitted", "onHistoryStateUpdated",
  ];
  for (const name of names) {
    assert.strictEqual(addCounts[name] || 0, 0, `${name} must not be registered before start`);
  }
});

test("all listeners removed after record stop", () => {
  const { addCounts, removeCounts, start, stop } = makeBackground();
  start();
  stop();
  const names = [
    "onBeforeRequest", "onSendHeaders", "onHeadersReceived",
    "onBeforeRedirect", "onCompleted", "onErrorOccurred",
    "onCommitted", "onHistoryStateUpdated",
  ];
  for (const name of names) {
    assert.ok((addCounts[name] || 0) > 0, `${name} must have been added during start`);
    assert.strictEqual(
      removeCounts[name] || 0,
      addCounts[name] || 0,
      `${name} remove count must match add count`,
    );
  }
});

// ─── response tee ──────────────────────────────────────────────────────────

test("3-chunk body written to filter byte-identical and in order", () => {
  const { start, beginRequest, completeRequest, portMessages, getFilter } = makeBackground();
  start();
  const ret = beginRequest("req1", "application/json");

  // onHeadersReceived must return {} — no BlockingResponse modification (API.md §7).
  // Object originates from a VM context so we check structure rather than identity.
  assert.ok(
    ret !== null && typeof ret === "object" && Object.keys(ret).length === 0,
    "onHeadersReceived must return {} (no header modification)",
  );

  const f = getFilter();
  assert.ok(f, "filter must be created for allowed content-type");

  // Drive 3 small chunks through the filter
  const c1 = new Uint8Array([123, 34, 107, 34]).buffer; // {"k
  const c2 = new Uint8Array([58, 49, 125]).buffer;       // :1}
  const c3 = new Uint8Array([10]).buffer;                // \n
  f.ondata({ data: c1 });
  f.ondata({ data: c2 });
  f.ondata({ data: c3 });
  f.onstop();

  completeRequest("req1");

  // All 3 chunks written to the page in order, byte-identical
  assert.strictEqual(f.written.length, 3, "must have exactly 3 write calls");
  assert.deepEqual(new Uint8Array(f.written[0]), new Uint8Array(c1), "chunk 1 byte-identical");
  assert.deepEqual(new Uint8Array(f.written[1]), new Uint8Array(c2), "chunk 2 byte-identical");
  assert.deepEqual(new Uint8Array(f.written[2]), new Uint8Array(c3), "chunk 3 byte-identical");
  assert.ok(f.closed, "filter must be closed on onstop");
  assert.ok(!f.disconnected, "filter must not be disconnected for small body");

  // Record has resp_body with a shape (not truncated / skipped)
  const rec = portMessages.find((m) => m.layer === "net");
  assert.ok(rec, "net record must be emitted");
  assert.ok(rec.resp_body, "resp_body must be present");
  assert.ok(rec.resp_body.kind !== "truncated" && rec.resp_body.kind !== "skipped",
    "resp_body must not be truncated or skipped for small body");
});

test("response body over 256 KiB: filter disconnected and record says truncated", () => {
  const { start, beginRequest, completeRequest, portMessages, getFilter } = makeBackground();
  start();
  beginRequest("req1", "application/json");

  const f = getFilter();
  assert.ok(f, "filter must be created");

  // One chunk just over the 256 KiB cap (BODY_CAP = 256 * 1024)
  const bigData = new Uint8Array(256 * 1024 + 1).buffer;
  f.ondata({ data: bigData });
  // Seen > BODY_CAP → disconnect() + finish() must have been called immediately

  assert.strictEqual(f.written.length, 1, "oversized chunk must still be written to page (tee)");
  assert.ok(f.disconnected, "filter.disconnect() must be called when body exceeds cap");

  completeRequest("req1");

  const rec = portMessages.find((m) => m.layer === "net");
  assert.ok(rec, "net record must still be emitted");
  assert.strictEqual(rec.resp_body.kind, "truncated", "resp_body.kind must be 'truncated'");
  assert.ok(rec.resp_body.size > 256 * 1024, "truncated size must reflect bytes seen");
});

test("in-flight budget released after truncation — subsequent request gets a filter", () => {
  const { start, beginRequest, getFilter } = makeBackground();
  start();

  // First request: oversized body → truncated → inflightBytes reduced back to 0
  beginRequest("req1", "application/json");
  const f1 = getFilter();
  assert.ok(f1, "first filter must be created");
  f1.ondata({ data: new Uint8Array(256 * 1024 + 1).buffer });
  assert.ok(f1.disconnected, "first filter must be disconnected");

  // Second request: budget released so a new filter should be created (not skipped)
  beginRequest("req2", "application/json");
  const f2 = getFilter();
  assert.ok(f2, "second filter must be created (in-flight budget was released)");
  assert.notStrictEqual(f2, f1, "second filter must be a fresh object");
});

// ─── post-stop request ─────────────────────────────────────────────────────

test("request arriving after record stop produces no record", () => {
  const { start, stop, beginRequest, getFilter, completeRequest, portMessages, listeners } =
    makeBackground();
  start();

  // Begin request while recording — creates an inflight entry
  beginRequest("req1", "application/json");
  const f = getFilter();
  if (f) {
    // Drive small body so finish() is reached
    const tiny = new Uint8Array([1, 2, 3]).buffer;
    f.ondata({ data: tiny });
    f.onstop();
  }

  const beforeStop = portMessages.filter((m) => m.layer === "net").length;

  // stop() calls detach() which clears the inflight map
  stop();

  // Simulate a late onCompleted event (in real browsers, events can arrive after removeListener)
  // inflight was cleared by detach() so the record is gone — nothing should be sent
  listeners.onCompleted({
    requestId: "req1", timeStamp: Date.now(), statusCode: 200, tabId: 1, frameId: 0,
  });

  const afterStop = portMessages.filter((m) => m.layer === "net").length;
  assert.strictEqual(afterStop, beforeStop, "no net record must be emitted after stop");
});

console.log("background.test.js: all tests queued");
