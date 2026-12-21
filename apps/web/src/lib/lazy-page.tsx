import { ErrorState, LoadingState } from "@amuniva/ui";
import { lazyRouteComponent, useRouter } from "@tanstack/react-router";
import type { ComponentType } from "react";
import { useI18n } from "./i18n";

export class ChunkError extends Error {}

export function chunkFailure(cause: unknown): never {
  throw new ChunkError("Page import failed", { cause });
}

// Keep imports on the route component itself so intent preloading works.
// TanStack otherwise automatically reloads for missing modules, which can
// discard unsaved input or a one-time token held only in memory.
export function lazyPage<T extends object>(
  load: () => Promise<T>,
  Page: ComponentType<T>,
) {
  return lazyRouteComponent(async () => {
    const page = await load().catch(chunkFailure);
    return { default: () => <Page {...page} /> };
  });
}

export function RoutePending() {
  const { t } = useI18n();
  return <LoadingState layout="page" label={t.loading} immediate />;
}

export function PageLoadError({ error }: { error: unknown }) {
  const { t } = useI18n();
  const router = useRouter();
  const missingChunk = error instanceof ChunkError;
  return (
    <ErrorState
      message={missingChunk ? t.pageLoadFailed : t.genericError}
      retryLabel={missingChunk ? t.reloadPage : t.retry}
      onRetry={() => {
        if (missingChunk) window.location.reload();
        else void router.invalidate();
      }}
    />
  );
}
