import {
  Button,
  Dialog,
  DialogCancel,
  LoadingState,
  PasswordField,
} from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { useRef } from "react";
import { downloadExport } from "../../lib/commands/export";
import { useI18n } from "../../lib/i18n";
import { factorQuery } from "../../lib/queries/security";
import { RequestError } from "../../lib/request-error";
import { RetryWait, type useRetryWait } from "../../lib/retry-wait";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { FactorCode } from "./factor-panel";
import { securityCopy } from "./security-copy";

export default function ExportDialog({
  onClose,
  retry,
}: {
  onClose: () => void;
  retry: ReturnType<typeof useRetryWait>;
}) {
  const { locale, t } = useI18n();
  const copy = securityCopy[locale];
  const factor = useQuery(factorQuery);
  const client = useQueryClient();
  const form = useRef<HTMLFormElement>(null);
  const mutation = useWriteMutation({
    gcTime: 0,
    retry: false,
    mutationFn: async () => {
      if (!form.current || !factor.data) return;
      const data = new FormData(form.current);
      const code = String(data.get("code") ?? "").trim();
      await downloadExport({
        currentPassword: String(data.get("currentPassword")),
        ...(factor.data.enabled && code ? { code } : {}),
      });
    },
    onError: retry.block,
    onSuccess: () => {
      form.current?.reset();
      void client.invalidateQueries({ queryKey: factorQuery.queryKey });
      onClose();
    },
  });
  return (
    <Dialog
      title={copy.data}
      closeLabel={t.close}
      closeDisabled={mutation.isPending}
      onClose={onClose}
    >
      <form
        ref={form}
        className="export-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (retry.blocked || mutation.isPending || !factor.isSuccess) return;
          retry.clear();
          mutation.mutate();
        }}
      >
        <p>{copy.exportNote}</p>
        {factor.isPending ? (
          <LoadingState label={t.loading} layout="list" />
        ) : factor.isError ? (
          <RequestError error={factor.error} onRetry={factor.refetch} />
        ) : (
          <>
            <PasswordField
              label={copy.current}
              name="currentPassword"
              autoComplete="current-password"
              required
              readOnly={mutation.isPending}
              showPasswordLabel={t.showPassword}
              hidePasswordLabel={t.hidePassword}
              resetKey={mutation.submittedAt}
            />
            {factor.data.enabled && <FactorCode busy={mutation.isPending} />}
            <RetryWait wait={retry.wait} />
            {mutation.isError && !retry.wait && (
              <RequestError
                error={mutation.error}
                onRetry={() => form.current?.requestSubmit()}
              />
            )}
            <div className="export-actions">
              <DialogCancel>{t.cancel}</DialogCancel>
              <Button
                type="submit"
                busy={mutation.isPending}
                disabled={retry.blocked}
              >
                {mutation.isPending ? copy.exporting : copy.download}
              </Button>
            </div>
          </>
        )}
      </form>
    </Dialog>
  );
}
