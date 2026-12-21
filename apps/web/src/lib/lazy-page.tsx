import { Alert, Button, LoadingState } from "@amuniva/ui";
import { lazyRouteComponent } from "@tanstack/react-router";
import type { ComponentType } from "react";
import { useI18n } from "./i18n";

export class ChunkError extends Error {}

// Keep imports on the route component itself so intent preloading works.
// TanStack otherwise automatically reloads for missing modules, which can
// discard unsaved input or a one-time token held only in memory.
export function lazyPage<T extends object>(
  load: () => Promise<T>,
  Page: ComponentType<T>,
) {
  return lazyRouteComponent(async () => {
    const page = await load().catch((cause: unknown) => {
      throw new ChunkError("Page import failed", { cause });
    });
    return { default: () => <Page {...page} /> };
  });
}

export function RoutePending() {
  const { t } = useI18n();
  return <LoadingState layout="page" label={t.loading} immediate />;
}

export function PageLoadError() {
  const { t } = useI18n();
  return (
    <div className="ui-error-state">
      <Alert>{t.pageLoadFailed}</Alert>
      <Button onClick={() => window.location.reload()}>{t.reloadPage}</Button>
    </div>
  );
}
