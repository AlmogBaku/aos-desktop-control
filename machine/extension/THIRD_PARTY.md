# Third-party provenance — recorder extension

- `content.js` and `background.js` are based on
  https://github.com/openadaptai/openadapt/tree/main/legacy/chrome_extension (MIT, © 2023 MLDSAI Inc.,
  Richard Abrich, and contributors; `LICENSE-openadapt`). They keep its structure (mode switching driven by the background, capturing-phase listeners with a per-event
  debounce map, one `sendMessage` seam) and drop its transport (loopback WebSocket), its replay mode,
  its DOM mutation (`data-id`/`data-tlbr-*` stamping) and its `visibleHTMLString` payload.
- `lib/dom-accessibility-api.umd.js` — https://github.com/eps1lon/dom-accessibility-api (MIT, license
  alongside), used for `computeAccessibleName`/`getRole`.
