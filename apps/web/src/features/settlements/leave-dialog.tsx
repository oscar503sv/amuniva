import { leaveHousehold } from "../../lib/commands/households";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { useQueryClient } from "@tanstack/react-query";
import { useNavigate } from "@tanstack/react-router";
import { Alert, Button, Icon } from "@amuniva/ui";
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
  lastMember,
  householdName,
  onClose,
}: {
  spaceId: string;
  lastAdmin: boolean;
  lastMember: boolean;
  householdName: string;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const client = useQueryClient();
  const navigate = useNavigate();
  const leave = useWriteMutation({
    mutationFn: async () => leaveHousehold(spaceId),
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
      <div className="planning-form shared-form">
        <strong className="household-warning">
          <Icon name="alert" />
          {householdName}
        </strong>
        {lastMember && (
          <p>
            {t.settlementArchiveHint.replace("{name}", () => householdName)}
          </p>
        )}
        <p>{t.settlementLeaveHint}</p>
        {(error || lastAdmin) && (
          <Alert tone="error">{t[error || "settlementLastAdmin"]}</Alert>
        )}
        <FinanceDialogActions>
          <Button
            variant="danger"
            busy={leave.isPending}
            disabled={lastAdmin || error === "settlementLastAdmin"}
            onClick={() => leave.mutate()}
          >
            {lastMember ? t.settlementLeaveAndArchive : t.settlementLeave}
          </Button>
        </FinanceDialogActions>
      </div>
    </FinanceDialog>
  );
}
