import { lazy, Suspense, useState } from "react";
import { Button, LoadingState } from "@amuniva/ui";
import { lookup } from "./lib/commands";
import { useCommand } from "./lib/use-command";
import { useI18n } from "./lib/i18n";

const Users = lazy(async () => ({ default: (await import("./users")).Users }));
type RecordData = Awaited<ReturnType<typeof lookup>>;
export function useRecord(back: string) {
  const { t } = useI18n();
  const [record, setRecord] = useState<RecordData>();
  const search = useCommand<RecordData, Parameters<typeof lookup>[0]>(
    lookup,
    setRecord,
  );
  const view = record && (
    <>
      <Button
        variant="quiet"
        icon="previous"
        onClick={() => setRecord(undefined)}
      >
        {back}
      </Button>
      <Suspense fallback={<LoadingState label={t.loading} layout="page" />}>
        <Users initial={record} />
      </Suspense>
    </>
  );
  return { search, view };
}
