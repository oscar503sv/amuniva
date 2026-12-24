import { lazy, Suspense, useEffect, useRef } from "react";
import { useRouter } from "@tanstack/react-router";
import { Button, LoadingState } from "@amuniva/ui";
import { lookup } from "./lib/commands";
import { useCommand } from "./lib/use-command";
import { useI18n } from "./lib/i18n";

const Users = lazy(async () => ({ default: (await import("./users")).Users }));

export function useRecord(back: string) {
  const { t } = useI18n();
  const router = useRouter();
  const heading = useRef<HTMLHeadingElement>(null);
  const returning = useRef<string | null>(null);
  const search = useCommand(lookup);
  const { data: record, reset } = search;

  // Detach even an in-flight lookup when navigating within the same section.
  useEffect(() => router.subscribe("onBeforeNavigate", reset), [router, reset]);
  useEffect(() => {
    if (record || !returning.current) return;
    const button = document.getElementById(returning.current);
    returning.current = null;
    (button?.matches(":enabled") ? button : heading.current)?.focus();
  }, [record]);

  function open(origin: string, query: string, household = false) {
    returning.current = origin;
    search.mutate({ query, household });
  }

  const view = record && (
    <>
      <Button variant="quiet" icon="previous" onClick={() => reset()}>
        {back}
      </Button>
      <Suspense fallback={<LoadingState label={t.loading} layout="page" />}>
        <Users initial={record} />
      </Suspense>
    </>
  );
  return { search, view, open, heading };
}
