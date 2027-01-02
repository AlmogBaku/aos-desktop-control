// Added to Selkies' page. The chat shows that page in a sandbox which may not read the clipboard or
// save files, so paste comes from the browser's own paste event, and the chat opens a file's address.
// It also makes a Mac's shortcuts work.
(() => {
  if (parent === window) return;
  // What changes on the desktop, for the chat's card around this page. null: this address has ended.
  const news = new EventSource("desktop-status");
  const tell = (status) => parent.postMessage({ type: "aos-desktop-control:status", status }, "*");
  news.onmessage = (e) => tell(JSON.parse(e.data));
  news.onerror = () => news.readyState === EventSource.CLOSED && tell(null);

  const send = (type, key = "v", code = "KeyV", mods = { ctrlKey: true }) => {
    const e = new KeyboardEvent(type, { key, code, ...mods, bubbles: true, cancelable: true });
    Object.defineProperty(e, "__selkiesClipReplay", { value: true }); // Selkies' mark for a key it held back for the clipboard
    window.dispatchEvent(e);
  };
  const paste = (text) => {
    postMessage({ type: "clipboardUpdateFromUI", text }, location.origin);
    setTimeout(() => (send("keydown"), send("keyup")), 100); // the text first, then the key that pastes it
  };
  // Selkies' own text fields, such as its clipboard panel, paste by themselves.
  const field = (el) => el.id !== "overlayInput" && /^(INPUT|TEXTAREA)$/.test(el.tagName);

  // A Mac's shortcuts, as the ones this Linux browser knows. Selkies alone sends Cmd as Alt until another
  // key follows, and leaves Option+Left as Alt+Left, which goes back a page.
  const MAC = {
    cmd: { ArrowLeft: ["Home"], ArrowRight: ["End"], ArrowUp: ["Home", "ctrlKey"], ArrowDown: ["End", "ctrlKey"], BracketLeft: ["ArrowLeft", "altKey"], BracketRight: ["ArrowRight", "altKey"] },
    option: { ArrowLeft: ["ArrowLeft", "ctrlKey"], ArrowRight: ["ArrowRight", "ctrlKey"], Backspace: ["Backspace", "ctrlKey"], Delete: ["Delete", "ctrlKey"] },
  };
  const tap = (key, code, mods) => (send("keydown", key, code, mods), send("keyup", key, code, mods));
  const command = (down) => send(down ? "keydown" : "keyup", "Control", "ControlLeft", { ctrlKey: down });
  const onMac = (e) => {
    if (!e.isTrusted || field(e.target)) return;
    const stop = () => (e.preventDefault(), e.stopImmediatePropagation());
    if (e.key === "Meta") return stop(), command(e.type === "keydown");
    if (e.type === "keyup" || /^(Shift|Control|Alt|CapsLock)/.test(e.code)) return;
    if (e.metaKey && !e.ctrlKey && e.code !== "KeyV") {
      stop();
      const to = MAC.cmd[e.code];
      if (!to && e.code !== "Backspace") return tap(e.key, e.code, { ctrlKey: true, shiftKey: e.shiftKey, altKey: e.altKey });
      command(false);
      if (to) tap(to[0], to[0], { [to[1]]: true, shiftKey: e.shiftKey });
      else {
        send("keydown", "Shift", "ShiftLeft", { shiftKey: true });
        tap("Home", "Home", { shiftKey: true });
        send("keyup", "Shift", "ShiftLeft", {});
        tap("Backspace", "Backspace", {});
      }
      command(true);
    } else if (e.altKey && !e.metaKey && !e.ctrlKey && MAC.option[e.code]) {
      stop();
      const [key, mod] = MAC.option[e.code];
      tap(key, key, { [mod]: true, shiftKey: e.shiftKey });
    }
  };
  if (/Mac/.test(navigator.userAgent)) for (const type of ["keydown", "keyup"]) addEventListener(type, onMac, true);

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
      paste(e.clipboardData.getData("text/plain"));
    },
    true,
  );
  // A phone has no key for it: the button is in the chat's view.
  addEventListener("message", (e) => e.source === parent && e.data?.type === "aos-desktop-control:paste" && paste(String(e.data.text)));
  addEventListener(
    "click",
    (e) => {
      // A mouse on the picture: the chat's view decides what it means while the person only watches.
      if (e.isTrusted && e.pointerType === "mouse" && e.target.id === "overlayInput") parent.postMessage({ type: "aos-desktop-control:click", count: e.detail }, "*");
      const a = e.target.closest?.("a[download]");
      if (!a || !a.href.startsWith(location.origin + "/")) return;
      e.preventDefault();
      parent.postMessage({ type: "aos-desktop-control:file", url: a.href }, "*");
    },
    true,
  );
})();
