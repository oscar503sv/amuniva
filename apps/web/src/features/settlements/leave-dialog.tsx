import { apiClient, unwrap } from "@amuniva/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Alert, Button } from "@amuniva/ui";
import { useI18n } from "../../lib/i18n";
import { FinanceDialog, FinanceDialogActions } from "../finance";
import { settlementError } from "./payment-dialog";
import {
  publishRevocation,
  revokeHousehold,
} from "../../lib/household-revocation";

export function LeaveDialog({
  spaceId,
  lastAdmin,
  onClose,
}: {
  spaceId: string;
  lastAdmin: boolean;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const navigate = useNavigate();
  const leave = useMutation({
    mutationFn: async () =>
      unwrap(
        await apiClient.DELETE("/api/v1/spaces/{spaceId}/membership", {
          params: { path: { spaceId } },
        }),
      ),
    onSuccess: async () => {
      publishRevocation(spaceId);
      await revokeHousehold(client, spaceId);
      await navigate({ to: "/app", replace: true });
    },
  });
  const error = leave.error && settlementError(leave.error);
  return (
    <FinanceDialog
      title={t.settlementLeave}
      onClose={onClose}
      closeDisabled={leave.isPending}
    >
      <p>{t.settlementLeaveHint}</p>
      {(error || lastAdmin) && (
        <Alert tone="error">{t[error || "settlementLastAdmin"]}</Alert>
      )}
      <FinanceDialogActions>
        <Button
          busy={leave.isPending}
          disabled={lastAdmin || error === "settlementLastAdmin"}
          onClick={() => leave.mutate()}
        >
          {t.settlementLeave}
        </Button>
      </FinanceDialogActions>
    </FinanceDialog>
  );
}
