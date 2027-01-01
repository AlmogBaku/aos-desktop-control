import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import "./styles.css";
import { App } from "./App";
import { Link } from "./components/Link";

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    {window.parent === window ? <Link /> : <App />}
  </StrictMode>,
);
