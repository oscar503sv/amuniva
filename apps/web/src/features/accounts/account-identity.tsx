import type { ApiSchemas } from "@amuniva/api-client";
import { Icon, type IconName } from "@amuniva/ui";
import "./account-identity.css";

type Account = ApiSchemas["Account"];

const identities = {
  CASH: ["wallet", "sage"],
  BANK: ["bank", "ocean"],
  OTHER_ASSET: ["budget", "moss"],
  RECEIVABLE: ["income", "sand"],
  LOAN: ["payments", "clay"],
  INFORMAL_DEBT: ["household", "plum"],
  OTHER_LIABILITY: ["expense", "terracotta"],
} satisfies Record<
  Exclude<Account["type"], "CREDIT_CARD">,
  [IconName, ApiSchemas["CardColor"]]
>;

export function CardArtwork() {
  return (
    <svg
      className="card-artwork"
      viewBox="0 0 180 120"
      fill="none"
      stroke="currentColor"
      aria-hidden="true"
    >
      <path d="M1 105C53 12 87 133 181 23M7 119C61 30 100 145 181 43M24 120C72 58 115 149 181 64" />
    </svg>
  );
}

export function AccountMark({ account }: { account: Account }) {
  if (account.type === "CREDIT_CARD") {
    return (
      <span
        className="account-mark"
        data-card-color={account.creditCard?.color ?? "green"}
        aria-hidden="true"
      >
        <CardArtwork />
        <svg viewBox="0 0 20 15" fill="none" stroke="currentColor">
          <rect x="1" y="1" width="18" height="13" rx="3" />
          <path d="M1 5h5v5H1m18 0h-5V5h5M6 5V1m8 13v-4" />
        </svg>
      </span>
    );
  }
  const [icon, skin] = identities[account.type];
  return (
    <span className="account-mark" data-skin={skin} aria-hidden="true">
      <Icon name={icon} />
    </span>
  );
}
