import { useEffect, useMemo, useState } from "react";
import { BrowserScreen } from "@/components/BrowserScreen";
import { DesktopScreen } from "@/components/DesktopScreen";
import { _setBridge } from "@/lib/api";
import { BridgeContext, createBridge, useBridge, type ViewKind } from "@/lib/bridge";

export function App() {
  const bridge = useMemo(() => {
    const b = createBridge();
    _setBridge(b);
    return b;
  }, []);
  return (
    <BridgeContext.Provider value={bridge}>
      <View />
    </BridgeContext.Provider>
  );
}

// The same page serves both views; the tool result says which one it is.
function View() {
  const bridge = useBridge();
  const [view, setView] = useState<ViewKind | null>(null);
  useEffect(() => {
    void bridge.viewReady.then(setView);
  }, [bridge]);
  if (!view) return null;
  return view === "browser" ? <BrowserScreen /> : <DesktopScreen />;
}
