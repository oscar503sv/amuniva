import "@fontsource-variable/plus-jakarta-sans";
import "@amuniva/ui/styles.css";
import "./styles.css";
import { RouterProvider } from "@tanstack/react-router";
import { createRoot } from "react-dom/client";
import { takeLinkToken } from "./lib/link-token";
import { publicLocale } from "./lib/public-locale";
import { rejectNonNumericTyping } from "./lib/numeric-input";
import { monitoringConfig } from "./lib/monitoring-config";
import { makeRouter } from "./router";

function start() {
  const token = takeLinkToken(window.location, window.history);
  const path = window.location.pathname;
  const locale = publicLocale(window.location.search);
  document.documentElement.lang = locale;
  const router = makeRouter(
    locale,
    undefined,
    token ? { path, token } : undefined,
  );
  document.addEventListener("beforeinput", rejectNonNumericTyping);
  const mount = document.getElementById("root");
  if (!mount) throw new Error("Missing React root");
  const meta = document.querySelector<HTMLMetaElement>(
    'meta[name="amuniva-monitoring"]',
  );
  const config = monitoringConfig(meta);
  if (config) {
    let capture: ((error: unknown) => void) | undefined;
    router.update({
      context: router.options.context,
      defaultOnCatch: (error) => capture?.(error),
    });
    const load = () =>
      void import("./lib/monitoring")
        .then(({ startMonitoring }) => {
          capture = startMonitoring(
            config,
            () => router.state.matches.at(-1)?.fullPath,
          );
        })
        .catch(() => {
          /* Monitoring must never block the SPA. */
        });
    if (window.requestIdleCallback)
      window.requestIdleCallback(load, { timeout: 5000 });
    else window.addEventListener("load", load, { once: true });
  }
  createRoot(mount).render(<RouterProvider router={router} />);
}

start();
