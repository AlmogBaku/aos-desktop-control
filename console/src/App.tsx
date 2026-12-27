import { useMemo } from "react";
import { Screen } from "@/components/Screen";
import { BridgeContext, createBridge } from "@/lib/bridge";

export function App() {
  const bridge = useMemo(createBridge, []);
  return (
    <BridgeContext.Provider value={bridge}>
      <Screen />
    </BridgeContext.Provider>
  );
}
