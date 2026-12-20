import { apiClient, unwrap } from "@amuniva/api-client";
import type { ApiSchemas } from "@amuniva/api-client";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Alert, Button } from "@amuniva/ui";
import { clearPendingScope } from "../../lib/pending-attempts";
import { useI18n } from "../../lib/i18n";
import { householdMembersKey } from "../../lib/queries/household-members";
import { sharedExpenseKeys } from "../../lib/queries/shared-expenses";
import { spacesKey } from "../../lib/queries/spaces";
import { FinanceDialog, FinanceDialogActions, QueryState } from "../finance";
import { householdInvitationsKey } from "../household/invitations";
import { settlementError } from "./payment-dialog";
import {
  personalBalancesKey,
  settlementKey,
  useSettlementIdentity,
} from "./queries";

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
  const identity = useSettlementIdentity();
  const leave = useMutation({
    mutationFn: async ({ userId }: { userId: string }) => {
      await unwrap(
        await apiClient.DELETE("/api/v1/spaces/{spaceId}/membership", {
          params: { path: { spaceId } },
        }),
      );
      return userId;
    },
    onSuccess: async (userId) => {
      clearPendingScope(client, `${userId}/${spaceId}`);
      const keys = [
        sharedExpenseKeys.household(spaceId),
        settlementKey(spaceId),
        [...householdMembersKey, spaceId],
        [...householdInvitationsKey, spaceId],
        ["finance", spaceId],
        sharedExpenseKeys.inbox,
      ];
      await Promise.all([
        client.cancelQueries({ queryKey: spacesKey }),
        ...keys.map((queryKey) => client.cancelQueries({ queryKey })),
      ]);
      client.setQueriesData<ApiSchemas["Space"][]>(
        { queryKey: spacesKey },
        (spaces) => spaces?.filter(({ id }) => id !== spaceId),
      );
      for (const queryKey of keys) client.removeQueries({ queryKey });
      await navigate({ to: "/app", replace: true });
      void client.invalidateQueries({ queryKey: spacesKey });
      void client.invalidateQueries({ queryKey: personalBalancesKey });
      void client.invalidateQueries({ queryKey: sharedExpenseKeys.inbox });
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
      <QueryState query={identity} />
      {(error || lastAdmin) && (
        <Alert tone="error">{t[error || "settlementLastAdmin"]}</Alert>
      )}
      <FinanceDialogActions>
        <Button
          busy={leave.isPending}
          disabled={
            !identity.data || lastAdmin || error === "settlementLastAdmin"
          }
          onClick={() => {
            if (identity.data) leave.mutate({ userId: identity.data });
          }}
        >
          {t.settlementLeave}
        </Button>
      </FinanceDialogActions>
    </FinanceDialog>
  );
}
