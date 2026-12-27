// Added to Selkies' page. The chat shows that page in a sandbox which may not read the clipboard or
// save files, so paste comes from the browser's own paste event, and the chat opens a file's address.
(() => {
  if (parent === window) return;
  const send = (type) => {
    const e = new KeyboardEvent(type, { key: "v", code: "KeyV", ctrlKey: true, bubbles: true, cancelable: true });
    Object.defineProperty(e, "__selkiesClipReplay", { value: true }); // Selkies' mark for a key it held back for the clipboard
    window.dispatchEvent(e);
  };
  // Selkies' own text fields, such as its clipboard panel, paste by themselves.
  const field = (el) => el.id !== "overlayInput" && /^(INPUT|TEXTAREA)$/.test(el.tagName);

  addEventListener(
    "keydown",
    (e) => {
      if (e.code === "KeyV" && (e.ctrlKey || e.metaKey) && !e.altKey && e.isTrusted && !field(e.target)) e.stopImmediatePropagation();
    },
    true,
  );
  addEventListener(
    "paste",
    (e) => {
      if (field(e.target)) return;
      e.preventDefault();
      postMessage({ type: "clipboardUpdateFromUI", text: e.clipboardData.getData("text/plain") }, location.origin);
      setTimeout(() => (send("keydown"), send("keyup")), 100); // the text first, then the key that pastes it
    },
    true,
  );
  addEventListener(
    "click",
    (e) => {
      const a = e.target.closest?.("a[download]");
      if (!a || !a.href.startsWith(location.origin + "/")) return;
      e.preventDefault();
      parent.postMessage({ type: "aos-desktop:file", url: a.href }, "*");
    },
    true,
  );
})();
