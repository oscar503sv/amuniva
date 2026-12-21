import { PrivateAmountInput } from "../../layout/private-amount-field";
import { useI18n } from "../../lib/i18n";
import { useMoneyFormat } from "../../lib/privacy";
import type { HouseholdMember } from "../../lib/queries/household-members";
import { basisPointsToPercent } from "./split";
import type { FormState, Evaluation } from "./register-form";

// Equal percentages in basis points; the first members take the leftover.
export function evenPercentages(
  ids: readonly string[],
): Record<string, string> {
  const count = BigInt(ids.length);
  if (count === 0n) return {};
  const base = 10_000n / count;
  const extra = Number(10_000n % count);
  return Object.fromEntries(
    ids.map((id, index) => [
      id,
      basisPointsToPercent(base + (index < extra ? 1n : 0n)),
    ]),
  );
}

type SplitState = Pick<FormState, "method" | "values" | "selected">;
export function SplitParticipants({
  ordered,
  state,
  evaluation,
  submitted,
  formId,
  update,
  negative = false,
}: {
  ordered: readonly HouseholdMember[];
  state: SplitState;
  evaluation: Pick<Evaluation, "shares"> & {
    errors: Pick<Evaluation["errors"], "values">;
  };
  submitted: boolean;
  formId: string;
  update: (change: Partial<Pick<SplitState, "selected" | "values">>) => void;
  negative?: boolean;
}) {
  const { t, locale } = useI18n();
  const { renderMoney, hidden } = useMoneyFormat();
  const nameOf = (member: HouseholdMember) =>
    (member.displayName ?? t.householdUnnamedMember) +
    (member.isSelf ? ` (${t.sharedYou})` : "");

  function toggleParticipant(id: string, checked: boolean) {
    const selected = checked
      ? [...state.selected, id]
      : state.selected.filter((value) => value !== id);
    const values = { ...state.values };
    if (!checked) delete values[id];
    update({
      selected,
      values:
        state.method === "PERCENT" && !checked
          ? evenPercentages(
              ordered
                .map((member) => member.id)
                .filter((value) => selected.includes(value)),
            )
          : values,
    });
  }

  return (
    <ul className="shared-participants">
      {ordered.map((member) => {
        const checked = state.selected.includes(member.id);
        const share = evaluation.shares?.get(member.id);
        const valueError = submitted
          ? evaluation.errors.values[member.id]
          : undefined;
        return (
          <li key={member.id} className="shared-participant">
            <label className="shared-check">
              <input
                type="checkbox"
                checked={checked}
                onChange={(event) =>
                  toggleParticipant(member.id, event.target.checked)
                }
              />
              <span>{nameOf(member)}</span>
            </label>
            {checked && state.method !== "EQUAL" && (
              <div className="shared-participant__input">
                <PrivateAmountInput
                  key={
                    state.method === "PERCENT"
                      ? state.selected.join("/")
                      : state.method
                  }
                  privatePlaceholder={
                    state.method === "PERCENT"
                      ? t.sharedPercentHidden
                      : undefined
                  }
                  className="ui-control"
                  inputMode="decimal"
                  autoComplete="off"
                  maxLength={16}
                  aria-label={(state.method === "PERCENT"
                    ? t.sharedFormPercentOf
                    : t.sharedFormAmountOf
                  ).replace(
                    "{name}",
                    member.displayName ?? t.householdUnnamedMember,
                  )}
                  aria-invalid={valueError ? true : undefined}
                  aria-describedby={
                    valueError ? `${formId}-${member.id}-error` : undefined
                  }
                  value={state.values[member.id] ?? ""}
                  onChange={(event) =>
                    update({
                      values: {
                        ...state.values,
                        [member.id]: event.target.value,
                      },
                    })
                  }
                />
                {!hidden && (
                  <span aria-hidden="true">
                    {state.method === "PERCENT" ? "%" : t.usdCurrency}
                  </span>
                )}
              </div>
            )}
            {checked && share !== undefined && (
              <output className="shared-share">
                {renderMoney((negative ? -share : share).toString(), locale)}
              </output>
            )}
            {valueError && (
              <span
                id={`${formId}-${member.id}-error`}
                className="ui-field__error shared-participant__error"
              >
                {t[valueError]}
              </span>
            )}
          </li>
        );
      })}
    </ul>
  );
}
