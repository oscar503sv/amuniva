import { BalanceSummary } from "./balance-summary";
import { Link } from "@tanstack/react-router";
import { PageHeader } from "../../layout/page-header";
import { Contributions, HouseholdScope } from "../shared-expenses";
import type { HouseholdContext } from "../shared-expenses";
import { useI18n } from "../../lib/i18n";
import { QueryState } from "../finance";
import {
  useHouseholdBalances,
  useHouseholdPayments,
} from "../../lib/queries/settlements";
import { PairList, PaymentReadLimit, otherParty } from "./balances";

export function HouseholdBalancesPage({ timeZone }: { timeZone: string }) {
  const { t } = useI18n();
  return (
    <div className="shared-page">
      <PageHeader actions={null} back="household">
        {t.balances}
      </PageHeader>
      <HouseholdScope>
        {(context) => (
          <HouseholdBalances
            key={context.spaceId}
            context={context}
            timeZone={timeZone}
          />
        )}
      </HouseholdScope>
    </div>
  );
}

function HouseholdBalances({
  context,
  timeZone,
}: {
  context: HouseholdContext;
  timeZone: string;
}) {
  const { t } = useI18n();
  const { spaceId, members, selfId } = context;
  const balances = useHouseholdBalances(spaceId);
  const payments = useHouseholdPayments(spaceId);
  const ownPayments = (payments.data ?? []).filter(
    (payment) => payment.creditorId === selfId || payment.debtorId === selfId,
  );
  const ids = new Set(
    members.filter(({ isSelf }) => !isSelf).map(({ id }) => id),
  );
  const hasFormer =
    (balances.data ?? []).some(
      ({ counterpartyId }) => !ids.has(counterpartyId),
    ) ||
    (selfId !== undefined &&
      ownPayments.some((payment) => !ids.has(otherParty(payment, selfId))));
  const pairs = selfId
    ? Array.from(ids, (id) => ({
        id,
        householdId: spaceId,
        name:
          members.find((member) => member.id === id)?.displayName ??
          t.balanceOther,
        position: balances.data?.find(
          (balance) => balance.counterpartyId === id,
        ),
        payments: ownPayments.filter(
          (payment) => otherParty(payment, selfId) === id,
        ),
      }))
    : [];
  return (
    <>
      <QueryState query={balances} layout="list" />
      <QueryState query={payments} layout="list" />
      {selfId && balances.isSuccess && payments.isSuccess && (
        <>
          {pairs.length > 0 && <BalanceSummary pairs={pairs} />}
          <PairList
            pairs={pairs}
            selfId={selfId}
            timeZone={timeZone}
            personal={false}
            title={t.balanceActiveMembers}
          />
        </>
      )}
      {hasFormer && (
        <p>
          <Link
            to="/app"
            hash="former-balances"
            className="ui-button ui-button--secondary"
          >
            {t.balanceFormerLink}
          </Link>
        </p>
      )}
      <PaymentReadLimit payments={ownPayments} />
      <Contributions spaceId={spaceId} summary />
    </>
  );
}
