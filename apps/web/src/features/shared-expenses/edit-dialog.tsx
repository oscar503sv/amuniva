import { useI18n } from "../../lib/i18n";
import { formatMinorToDecimal } from "../../lib/money";
import {
  useExpenseFunding,
  type SharedExpense,
} from "../../lib/queries/shared-expenses";
import { FinanceDialog, QueryState } from "../finance";
import type { HouseholdContext } from "./household-scope";
import { RegisterExpenseDialog } from "./register-dialog";
import { basisPointsToPercent } from "./split";

export default function EditDialog({
  expense,
  context,
  timeZone,
  onClose,
  onRegistered,
}: {
  expense: SharedExpense;
  context: HouseholdContext;
  timeZone: string;
  onClose: () => void;
  onRegistered: (id: string) => void;
}) {
  const { t } = useI18n();
  const { members, personalSpaceId, selfId, spaceId } = context;
  const own = expense.payerId === selfId;
  const funding = useExpenseFunding(
    own ? personalSpaceId : undefined,
    expense.id,
  );
  if (!personalSpaceId) return null;
  if (own && !funding.isSuccess)
    return (
      <FinanceDialog title={t.sharedEditTitle} onClose={onClose}>
        <QueryState query={funding} />
      </FinanceDialog>
    );
  const active = expense.allocations.filter((a) =>
    members.some((m) => m.id === a.userId),
  );
  const method = expense.splitMethod;
  const initial = {
    description: expense.description,
    date: expense.expenseDate,
    payerId: expense.payerId,
    amount: formatMinorToDecimal(BigInt(expense.totalMinor)),
    method,
    selected: active.map((a) => a.userId),
    values: Object.fromEntries(
      active.map((a) => [
        a.userId,
        method === "PERCENT"
          ? basisPointsToPercent(a.basisPoints ?? 0)
          : method === "AMOUNTS"
            ? formatMinorToDecimal(BigInt(a.amountMinor))
            : "",
      ]),
    ),
    accountId: funding.data?.accountId ?? "",
    categoryId: funding.data?.categoryId ?? "",
  };
  return (
    <RegisterExpenseDialog
      spaceId={spaceId}
      personalSpaceId={personalSpaceId}
      members={members}
      timeZone={timeZone}
      rule={undefined}
      edit={{
        id: expense.id,
        initial,
        removed: active.length !== expense.allocations.length,
      }}
      onClose={onClose}
      onRegistered={onRegistered}
    />
  );
}
