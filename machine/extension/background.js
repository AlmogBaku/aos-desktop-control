/* aos-desktop-control recorder — background (Firefox MV2, persistent). D4/D8/D9.
 * Native port to the forwarder (machine/forward.py); capture is OFF unless it says `record start`. While recording:
 * webRequest (main_frame, sub_frame, xmlhttprequest, websocket) → `net` records; webNavigation → `nav`;
 * content-script `dom` records forwarded. Response bodies pass through a tee filter, reduced to structure. */
(function () {
  "use strict";
  const R = globalThis.AosRedact;
  const HOST = "aos_desktop_recorder";
  const TYPES = ["main_frame", "sub_frame", "xmlhttprequest", "websocket"];
  const FILTER = { urls: ["<all_urls>"], types: TYPES };
  const BODY_CAP = 256 * 1024, MAX_FILTERS = 16, MAX_INFLIGHT_BYTES = 4 * 1024 * 1024;

  let port = null, recording = false, nonce = null;
  const inflight = new Map();          // requestId → partial record
  let activeFilters = 0, inflightBytes = 0;

  function send(rec) { if (port && recording) { try { port.postMessage(rec); } catch (_) {} } }
  function base(layer, details) {
    return { v: R.SCHEMA_VERSION, layer, t_browser: Date.now(), nonce, tab: details.tabId, frame: details.frameId };
  }
  function broadcastMode() {
    browser.tabs.query({}).then(tabs => { for (const t of tabs) browser.tabs.sendMessage(t.id, { kind: "mode", recording }).catch(() => {}); }).catch(() => {});
  }

  // ---- webRequest ----
  function onBeforeRequest(d) {
    const rec = Object.assign(base("net", d), {
      req: R.capText(d.requestId), method: R.capText(d.method), type: d.type, url: R.urlString(R.reduceUrl(d.url)),
      initiator: R.urlString(R.reduceUrl(d.originUrl || d.documentUrl || "")), t_start: d.timeStamp,
    });
    if (d.requestBody) {
      if (d.requestBody.formData) rec.req_body = R.reduceFormData(d.requestBody.formData);
      else if (d.requestBody.raw && d.requestBody.raw[0] && d.requestBody.raw[0].bytes) {
        const size = d.requestBody.raw[0].bytes.byteLength;
        // Content-Type is only known at onSendHeaders; decode here only if it parses as JSON, else size only.
        if (size <= BODY_CAP) { try { const txt = new TextDecoder().decode(d.requestBody.raw[0].bytes); JSON.parse(txt); rec.req_body = R.reduceJsonText(txt); } catch (_) { rec.req_body = { kind: "raw", size }; } }
        else rec.req_body = { kind: "raw", size };
      }
    }
    inflight.set(d.requestId, rec);
  }
  function onSendHeaders(d) { const r = inflight.get(d.requestId); if (r) r.req_headers = R.headerNames(d.requestHeaders); }
  function contentType(headers) { const h = (headers || []).find(x => x.name.toLowerCase() === "content-type"); return h ? h.value : ""; }
  function onHeadersReceived(d) {
    const r = inflight.get(d.requestId); if (!r) return {};
    r.status = d.statusCode; r.resp_headers = R.headerNames(d.responseHeaders);
    const ct = contentType(d.responseHeaders); r.resp_type = R.capText(ct.split(";")[0]);
    const lenH = (d.responseHeaders || []).find(x => x.name.toLowerCase() === "content-length");
    const declared = lenH ? parseInt(lenH.value, 10) : NaN;
    if (!R.bodyTypeAllowed(ct) || d.type === "websocket" || (declared > BODY_CAP) || activeFilters >= MAX_FILTERS || inflightBytes >= MAX_INFLIGHT_BYTES) {
      r.resp_body = { kind: "skipped", size: isNaN(declared) ? undefined : declared };
      return {};
    }
    // Pass-through tee: every chunk is written to the page immediately; we only keep ≤ BODY_CAP bytes.
    let filter; try { filter = browser.webRequest.filterResponseData(d.requestId); } catch (_) { r.resp_body = { kind: "skipped" }; return {}; }
    activeFilters++; const chunks = []; let seen = 0;
    let done = false;
    const finish = () => {
      if (done) return; done = true;
      activeFilters--; inflightBytes -= seen; if (seen > BODY_CAP) { r.resp_body = { kind: "truncated", size: seen }; return; }
      try { const txt = new TextDecoder().decode(concat(chunks)); r.resp_body = /json/.test(ct) ? R.reduceJsonText(txt) : { kind: "text", size: txt.length }; }
      catch (_) { r.resp_body = { kind: "undecodable", size: seen }; }
    };
    filter.ondata = (ev) => {
      filter.write(ev.data);                                   // pass-through first, always
      seen += ev.data.byteLength; inflightBytes += ev.data.byteLength;
      if (seen <= BODY_CAP) chunks.push(ev.data);
      else { try { filter.disconnect(); } catch (_) {} finish(); }   // no onstop after disconnect (SEC-API-15)
    };
    filter.onstop = () => { try { filter.close(); } catch (_) {} finish(); };
    filter.onerror = () => { try { filter.disconnect(); } catch (_) {} finish(); };
    return {};
  }
  function concat(chunks) { const n = chunks.reduce((a, c) => a + c.byteLength, 0); const out = new Uint8Array(n); let o = 0; for (const c of chunks) { out.set(new Uint8Array(c), o); o += c.byteLength; } return out; }
  function onCompleted(d) { const r = inflight.get(d.requestId); if (!r) return; r.t_end = d.timeStamp; r.status = r.status || d.statusCode; inflight.delete(d.requestId); send(r); }
  function onError(d) { const r = inflight.get(d.requestId); if (!r) return; r.error = R.capText(d.error); inflight.delete(d.requestId); send(r); }
  function onRedirect(d) { const r = inflight.get(d.requestId); if (!r) return; (r.redirects = r.redirects || []).push({ status: d.statusCode, to: R.urlString(R.reduceUrl(d.redirectUrl)) }); }

  // ---- webNavigation (SPA + full) ----
  function nav(kind) { return (d) => send(Object.assign(base("nav", d), { kind, url: R.urlString(R.reduceUrl(d.url)), transition: d.transitionType || "" })); }
  const onCommitted = nav("committed"), onHistory = nav("history");

  function attach() {
    browser.webRequest.onBeforeRequest.addListener(onBeforeRequest, FILTER, ["requestBody"]);
    browser.webRequest.onSendHeaders.addListener(onSendHeaders, FILTER, ["requestHeaders"]);
    browser.webRequest.onHeadersReceived.addListener(onHeadersReceived, FILTER, ["blocking", "responseHeaders"]);
    browser.webRequest.onBeforeRedirect.addListener(onRedirect, FILTER);
    browser.webRequest.onCompleted.addListener(onCompleted, FILTER);
    browser.webRequest.onErrorOccurred.addListener(onError, FILTER);
    browser.webNavigation.onCommitted.addListener(onCommitted);
    browser.webNavigation.onHistoryStateUpdated.addListener(onHistory);
  }
  function detach() {
    browser.webRequest.onBeforeRequest.removeListener(onBeforeRequest);
    browser.webRequest.onSendHeaders.removeListener(onSendHeaders);
    browser.webRequest.onHeadersReceived.removeListener(onHeadersReceived);
    browser.webRequest.onBeforeRedirect.removeListener(onRedirect);
    browser.webRequest.onCompleted.removeListener(onCompleted);
    browser.webRequest.onErrorOccurred.removeListener(onError);
    browser.webNavigation.onCommitted.removeListener(onCommitted);
    browser.webNavigation.onHistoryStateUpdated.removeListener(onHistory);
    inflight.clear();
  }

  // ---- content-script records ----
  browser.runtime.onMessage.addListener((msg, sender) => {
    if (!msg) return;
    if (msg.kind === "mode?") return Promise.resolve({ recording });
    if (msg.kind === "dom" && recording && msg.rec) {
      msg.rec.nonce = nonce; msg.rec.tab = sender.tab ? sender.tab.id : -1; msg.rec.frame_id = sender.frameId;
      send(msg.rec);
    }
  });

  // ---- windows: with or without the toolbar ----
  let shape = null; // "fullscreen": only the page; the toolbar shows when the mouse touches the top
  const fit = (w) => { if (shape) browser.windows.update(w.id, { state: shape }).catch(() => {}); };
  browser.windows.onCreated.addListener(fit);
  // A window whose last tab closes gets a new, empty one (service.py sets that, so that the browser goes
  // on). It must not cover another window.
  browser.tabs.onRemoved.addListener(async (_, info) => {
    if (info.isWindowClosing) return;
    const all = await browser.windows.getAll({ populate: true });
    const left = all.find((w) => w.id === info.windowId);
    if (all.length > 1 && left && left.tabs.length === 1 && /^about:(newtab|blank)$/.test(left.tabs[0].url)) browser.windows.remove(left.id);
  });

  // ---- protocol: {cmd:"window", state} | {cmd:"record start", nonce, t0} | {cmd:"record stop"} ; we send records and {kind:"hello"} ----
  function connect() {
    port = browser.runtime.connectNative(HOST);
    port.onMessage.addListener((m) => {
      if (!m || typeof m !== "object") return;
      if (m.cmd === "window") { shape = m.state; browser.windows.getAll().then((all) => all.forEach(fit)); }
      else if (m.cmd === "record start") { nonce = String(m.nonce || ""); recording = true; attach(); broadcastMode(); port.postMessage({ v: R.SCHEMA_VERSION, layer: "ctl", ack: "start", nonce, t_browser: Date.now() }); }
      else if (m.cmd === "record stop") { const wasOn = recording; recording = false; detach(); broadcastMode(); if (wasOn) { try { port.postMessage({ v: R.SCHEMA_VERSION, layer: "ctl", ack: "stop", nonce, t_browser: Date.now() }); } catch (_) {} } nonce = null; }
    });
    port.onDisconnect.addListener(() => { recording = false; detach(); broadcastMode(); port = null; setTimeout(connect, 2000); });
    port.postMessage({ v: R.SCHEMA_VERSION, layer: "ctl", hello: true, t_browser: Date.now() });
  }
  connect();
})();
