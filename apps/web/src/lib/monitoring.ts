import {
  captureException,
  globalHandlersIntegration,
  init,
  type ErrorEvent,
  type EventHint,
} from "@sentry/browser";
import { ApiError as ClientError } from "@amuniva/api-client";
import { ApiError } from "./api";
import type { makeRouter } from "../router";

type Route = ReturnType<
  typeof makeRouter
>["state"]["matches"][number]["fullPath"];
type Config = { dsn: string; environment: string; release: string };

function browserFamily() {
  const ua = navigator.userAgent;
  if (/Edg\//.test(ua)) return "Edge";
  if (/Firefox\//.test(ua)) return "Firefox";
  if (/Chrome\//.test(ua)) return "Chrome";
  if (/Safari\//.test(ua)) return "Safari";
  return "Other";
}

export function beforeBreadcrumb() {
  return null;
}

export function beforeSend(config: Config, route: () => Route | undefined) {
  return (event: ErrorEvent, hint: EventHint): ErrorEvent | null => {
    // HTTP failures are classified once by the API. Never forward a body,
    // attachment, arbitrary exception name, stack text or location.href.
    if (
      hint.originalException instanceof ClientError ||
      hint.originalException instanceof ApiError
    )
      return null;
    delete hint.attachments;
    const error = event.exception?.values?.at(-1);
    const kind =
      [
        "TypeError",
        "RangeError",
        "SyntaxError",
        "ReferenceError",
        "UnhandledRejection",
      ].find((name) => name === error?.type) ?? "Error";
    const frames = error?.stacktrace?.frames
      ?.flatMap(({ filename, lineno, colno }) => {
        if (
          !filename?.startsWith(location.origin + "/assets/") ||
          !Number.isSafeInteger(lineno) ||
          !Number.isSafeInteger(colno)
        )
          return [];
        // Keep positions to locate a fault within a release. Even a same-origin
        // filename can be forged via Error.stack or contain a query or fragment.
        return [{ filename: "bundle.js", lineno, colno, in_app: true }];
      })
      .slice(-12);
    const template = route();
    return {
      type: undefined,
      event_id: event.event_id,
      timestamp: event.timestamp,
      level: "error",
      platform: "javascript",
      release: config.release,
      environment: config.environment,
      transaction: template,
      tags: { component: "web", browser: browserFamily() },
      exception: {
        values: [
          {
            type: kind,
            value: kind,
            stacktrace: frames?.length ? { frames } : undefined,
          },
        ],
      },
      fingerprint: ["web", template ?? "unknown", kind, "{{ default }}"],
    };
  };
}

export function startMonitoring(
  config: Config,
  route: () => Route | undefined,
) {
  init({
    ...config,
    tunnel: "/monitoring/envelope",
    transportOptions: {
      fetchOptions: {
        credentials: "omit",
        referrerPolicy: "no-referrer",
        redirect: "error",
      },
    },
    defaultIntegrations: false,
    integrations: [globalHandlersIntegration()],
    sendClientReports: false,
    dataCollection: {
      userInfo: false,
      cookies: false,
      httpHeaders: false,
      httpBodies: [],
      urlQueryParams: false,
      stackFrameVariables: false,
      frameContextLines: 0,
    },
    beforeBreadcrumb,
    beforeSend: beforeSend(config, route),
  });
  return captureException;
}
