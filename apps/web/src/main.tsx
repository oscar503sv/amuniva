import "@fontsource-variable/plus-jakarta-sans";
import "@amuniva/ui/styles.css";
import "./styles.css";
import { RouterProvider } from "@tanstack/react-router";
import { createRoot } from "react-dom/client";
import { takeLinkToken } from "./lib/link-token";
import { browserLocale } from "./lib/messages";
import { makeRouter } from "./router";

function start() {
  const token = takeLinkToken(window.location, window.history);
  const path = window.location.pathname;
  const router = makeRouter(
    browserLocale(navigator.language),
    undefined,
    token ? { path, token } : undefined,
  );
  const mount = document.getElementById("root");
  if (!mount) throw new Error("Missing React root");
  createRoot(mount).render(<RouterProvider router={router} />);
}

start();
