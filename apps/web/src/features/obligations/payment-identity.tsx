import type { ReactNode } from "react";
import type { ApiSchemas } from "@amuniva/api-client";
import { Icon } from "@amuniva/ui";
import { AccountMark } from "../accounts";
import type { Obligation } from "../../lib/queries/obligations";

import "./obligations.css";

type Account = ApiSchemas["Account"];

export function paymentDestination(
  accounts: Account[],
  obligation?: Pick<Obligation, "loanAccountId" | "cardAccountId">,
) {
  const id = obligation?.cardAccountId || obligation?.loanAccountId;
  return id ? accounts.find((account) => account.id === id) : undefined;
}

export function PaymentIdentity({
  account,
  name,
  children,
}: {
  account?: Account;
  name?: string;
  children?: ReactNode;
}) {
  if (!name && !account) return null;
  return (
    <div className="payment-identity">
      {account ? (
        <AccountMark account={account} />
      ) : (
        <span className="payment-identity__calendar" aria-hidden="true">
          <Icon name="payments" />
        </span>
      )}
      <div>
        <strong>{name ?? account?.name}</strong>
        {name && account && name !== account.name && (
          <small>{account.name}</small>
        )}
        {children}
      </div>
    </div>
  );
}
