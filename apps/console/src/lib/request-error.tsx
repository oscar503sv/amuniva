import { useI18n } from "./i18n";
import { message } from "./errors";
import { Button } from "@amuniva/ui";
export function RequestError({
  error,
  retry,
}: {
  error: unknown;
  retry?: () => void;
}) {
  const { t } = useI18n();
  return error ? (
    <div role="alert">
      {t[message(error)]}
      {retry && (
        <Button variant="secondary" onClick={retry}>
          {t.retry}
        </Button>
      )}
    </div>
  ) : null;
}
