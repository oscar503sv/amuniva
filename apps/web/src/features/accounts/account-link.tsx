import type { ApiSchemas } from "@amuniva/api-client";
import { Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import { moneyStringToMinor } from "../../lib/money";
import { AccountMark, CardArtwork } from "./account-identity";
import "./account-link.css";

export function AccountLink({
  account,
  preview = false,
}: {
  account: ApiSchemas["Account"];
  preview?: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney } = useMoneyFormat();
  const money = (decimal: string) =>
    renderMoney(
      moneyStringToMinor(decimal, account.currency),
      locale,
      account.currency,
    );
  const card = account.type === "CREDIT_CARD";
  const balance = BigInt(moneyStringToMinor(account.balance, account.currency));
  const credit = card && balance < 0n;
  const balanceLabel = credit
    ? t.cardCreditBalance
    : card
      ? t.cardDebt
      : t.balance;
  return (
    <Link
      className="account-link"
      data-preview={preview}
      data-card-color={
        card && !preview ? (account.creditCard?.color ?? "green") : undefined
      }
      to="/app/accounts/$accountId"
      params={{ accountId: account.id }}
    >
      {card && !preview ? <CardArtwork /> : <AccountMark account={account} />}
      <span className="account-link__identity">
        <strong>{account.name}</strong>
        <small>{t[account.type]}</small>
      </span>
      <Icon name="next" />
      <span className="account-link__balance">
        <small className={preview && !credit ? "visually-hidden" : undefined}>
          {balanceLabel}
        </small>
        <strong>
          {renderMoney(
            (credit ? -balance : balance).toString(),
            locale,
            account.currency,
          )}
        </strong>
      </span>
      {!preview && account.earmarked != null && account.available != null && (
        <span className="account-link__funds">
          <small>
            {t.goalEarmarked} · {money(account.earmarked)}
          </small>
          <small>
            {t.goalAvailable} · {money(account.available)}
          </small>
          {account.earmarksOverdrawn && <small>{t.goalOverdrawn}</small>}
        </span>
      )}
      {!preview && card && account.creditCard?.paymentDueDay != null && (
        <small className="account-link__due">
          <Icon name="calendar" />
          {t.dueDay} · {account.creditCard.paymentDueDay}
        </small>
      )}
    </Link>
  );
}
