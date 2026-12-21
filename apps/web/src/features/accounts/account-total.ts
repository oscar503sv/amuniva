import type { ApiSchemas } from "@amuniva/api-client";
import { usdMinor } from "../../lib/format";

type Account = ApiSchemas["Account"];

export function accountTotal(
  accounts: Account[],
  classification: Account["class"],
) {
  return accounts.reduce(
    (total, account) =>
      account.class === classification
        ? total + usdMinor(account.balance)
        : total,
    0n,
  );
}
