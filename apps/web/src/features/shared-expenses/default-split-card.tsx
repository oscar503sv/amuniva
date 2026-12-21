import { PrivateAmountField } from "../../layout/private-amount-field";
import { usePrivacy } from "../../lib/privacy";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { Alert, Button, Card, SegmentedControl } from "@amuniva/ui";
import { useQueryClient } from "@tanstack/react-query";
import { useState } from "react";
import type { FormEvent } from "react";
import { useI18n } from "../../lib/i18n";
import type { HouseholdMember } from "../../lib/queries/household-members";
import {
  sharedExpenseKeys,
  useDefaultSplit,
} from "../../lib/queries/shared-expenses";
import type { DefaultSplitRule } from "../../lib/queries/shared-expenses";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { QueryState } from "../finance";
import {
  saveDefaultSplit,
  sharedExpenseError,
} from "../../lib/commands/shared-expenses";
import {
  basisPointsToPercent,
  memberOrder,
  parsePercentToBasisPoints,
} from "./split";
import "./shared-expenses.css";

// Visible to every member; only an ADMIN can edit (the server enforces it).
export function DefaultSplitCard({
  spaceId,
  members,
  admin,
}: {
  spaceId: string;
  members: readonly HouseholdMember[];
  admin: boolean;
}) {
  const { t } = useI18n();
  const { hidden } = usePrivacy();
  const query = useDefaultSplit(spaceId);
  const [editing, setEditing] = useState(false);
  const nameOf = (id: string) =>
    members.find((member) => member.id === id)?.displayName ??
    t.householdUnnamedMember;
  return (
    <Card className="shared-rule">
      <div className="shared-rule__header">
        <h3>{t.sharedDefaultSplit}</h3>
        {admin && query.isSuccess && !editing && (
          <Button
            icon="edit"
            variant="secondary"
            onClick={() => setEditing(true)}
          >
            {t.sharedDefaultSplitEdit}
          </Button>
        )}
      </div>
      <p className="shared-hint">{t.sharedDefaultSplitHint}</p>
      <QueryState query={query} layout="summary" />
      {query.isSuccess && !editing && (
        <>
          {query.data.splitMethod === "EQUAL" ? (
            <p>{t.sharedDefaultSplitEqual}</p>
          ) : (
            <>
              <p>{t.sharedDefaultSplitPercent}</p>
              <ul className="shared-rule__weights">
                {query.data.weights.map(({ userId, basisPoints }) => (
                  <li key={userId}>
                    {nameOf(userId)}:{" "}
                    {hidden
                      ? t.sharedPercentHidden
                      : `${basisPointsToPercent(basisPoints)} %`}
                  </li>
                ))}
              </ul>
            </>
          )}
          {!admin && (
            <p className="shared-hint">{t.sharedDefaultSplitAdminOnly}</p>
          )}
        </>
      )}
      {query.isSuccess && editing && (
        <RuleEditor
          spaceId={spaceId}
          members={members}
          rule={query.data}
          onClose={() => setEditing(false)}
        />
      )}
    </Card>
  );
}

function RuleEditor({
  spaceId,
  members,
  rule,
  onClose,
}: {
  spaceId: string;
  members: readonly HouseholdMember[];
  rule: DefaultSplitRule;
  onClose: () => void;
}) {
  const { t } = useI18n();
  const { hidden } = usePrivacy();
  const client = useQueryClient();
  const retry = useRetryWait();
  const ordered = memberOrder(members);
  const [method, setMethod] = useState(rule.splitMethod);
  const [values, setValues] = useState<Record<string, string>>(() =>
    Object.fromEntries(
      ordered.map(({ id }) => [
        id,
        basisPointsToPercent(
          rule.weights.find(({ userId }) => userId === id)?.basisPoints ?? 0,
        ),
      ]),
    ),
  );
  const [invalid, setInvalid] = useState(false);
  const mutation = useWriteMutation({
    mutationFn: (next: DefaultSplitRule) => saveDefaultSplit(spaceId, next),
    retry: false,
    onSuccess: async () => {
      await client.invalidateQueries({
        queryKey: sharedExpenseKeys.defaultSplit(spaceId),
      });
      onClose();
    },
    onError: (error) => retry.block(error),
  });

  function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (mutation.isPending || retry.blocked) return;
    if (method === "EQUAL") {
      setInvalid(false);
      retry.clear();
      mutation.mutate({ splitMethod: "EQUAL", weights: [] });
      return;
    }
    const weights = ordered.map(({ id }) => ({
      userId: id,
      points: parsePercentToBasisPoints(values[id] ?? ""),
    }));
    const sum = weights.reduce(
      (total, { points }) => total + (points ?? 0n),
      0n,
    );
    if (weights.some(({ points }) => points === null) || sum !== 10_000n) {
      setInvalid(true);
      return;
    }
    setInvalid(false);
    retry.clear();
    mutation.mutate({
      splitMethod: "PERCENT",
      weights: weights.map(({ userId, points }) => ({
        userId,
        basisPoints: Number(points),
      })),
    });
  }

  return (
    <form className="shared-form" noValidate onSubmit={submit}>
      <SegmentedControl<DefaultSplitRule["splitMethod"]>
        label={t.sharedDefaultSplitMethod}
        value={method}
        disabled={mutation.isPending}
        options={[
          { value: "EQUAL", label: t.sharedMethodEqual },
          { value: "PERCENT", label: t.sharedMethodPercent },
        ]}
        onChange={setMethod}
      />
      {method === "PERCENT" && (
        <div className="shared-rule__fields">
          {ordered.map((member) => (
            <PrivateAmountField
              privatePlaceholder={t.sharedPercentHidden}
              key={member.id}
              label={t.sharedDefaultSplitPercentOf.replace(
                "{name}",
                member.displayName ?? t.householdUnnamedMember,
              )}
              value={values[member.id] ?? ""}
              inputMode="decimal"
              autoComplete="off"
              maxLength={6}
              disabled={mutation.isPending}
              onChange={(event) => {
                setValues({ ...values, [member.id]: event.target.value });
                setInvalid(false);
              }}
            />
          ))}
        </div>
      )}
      <Alert>
        {invalid
          ? hidden
            ? t.sharedReviewSplit
            : t.sharedDefaultSplitSumInvalid
          : mutation.isError
            ? t[sharedExpenseError(mutation.error)]
            : undefined}
      </Alert>
      <RetryWait wait={retry.wait} />
      <div className="shared-actions">
        <Button
          type="submit"
          busy={mutation.isPending}
          disabled={retry.blocked}
        >
          {t.sharedDefaultSplitSave}
        </Button>
        <Button
          variant="secondary"
          disabled={mutation.isPending}
          onClick={onClose}
        >
          {t.cancel}
        </Button>
      </div>
    </form>
  );
}
