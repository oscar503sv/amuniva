import type { ApiSchemas } from "@amuniva/api-client";
import { moneyStringToMinor, type MinorUnits } from "./money";

export function eventContribution(m: ApiSchemas["Movement"]): MinorUnits {
  if (m.sharedExpense || m.reversalOf || m.reversedBy) return 0n;
  if (m.type === "EXPENSE")
    return BigInt(moneyStringToMinor(m.amount, m.currency));
  if (m.type === "LOAN_PAYMENT" && m.loanPayment)
    return (
      BigInt(moneyStringToMinor(m.loanPayment.interest, m.currency)) +
      BigInt(moneyStringToMinor(m.loanPayment.fees, m.currency))
    );
  return 0n;
}
