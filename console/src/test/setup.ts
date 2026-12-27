import "@testing-library/jest-dom/vitest";

// jsdom doesn't implement HTMLCanvasElement.getContext and logs a noisy
// "Not implemented" error when components like MicWaveform mount. The component
// already treats a missing context as "no canvas"; stub it to null so tests
// stay quiet without pulling in the heavy `canvas` package.
HTMLCanvasElement.prototype.getContext = (() => null) as typeof HTMLCanvasElement.prototype.getContext;

// jsdom doesn't implement window.matchMedia (used by Sonner and some Radix UI
// components for dark-mode detection). Stub it to a minimal working mock.
Object.defineProperty(window, "matchMedia", {
  writable: true,
  value: (query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addListener: () => {},
    removeListener: () => {},
    addEventListener: () => {},
    removeEventListener: () => {},
    dispatchEvent: () => false,
  }),
});

// jsdom has no layout, so nothing to observe.
globalThis.ResizeObserver ??= class {
  observe() {}
  unobserve() {}
  disconnect() {}
};
