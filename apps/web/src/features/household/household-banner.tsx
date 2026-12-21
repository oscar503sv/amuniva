import { Button, Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "../../lib/i18n";

export function HouseholdBanner({
  name,
  onRename,
}: {
  name: string;
  onRename?: () => void;
}) {
  const { t } = useI18n();
  return (
    <section className="household-banner">
      <div>
        <h2>{name}</h2>
        <p>{t.householdPrivacyHint}</p>
        <div className="household-actions">
          <Link
            className="ui-button ui-button--secondary"
            to="/app/household/expenses"
          >
            <span className="ui-button__label">
              <Icon name="expense" />
              {t.householdSeeExpenses}
            </span>
          </Link>
          <Link
            className="ui-button ui-button--secondary"
            to="/app/household/balances"
          >
            <span className="ui-button__label">
              <Icon name="transfer" />
              {t.householdSeeBalances}
            </span>
          </Link>
          <Link
            className="ui-button ui-button--secondary"
            to="/app/household/budgets"
          >
            <span className="ui-button__label">
              <Icon name="budget" />
              {t.householdBudget}
            </span>
          </Link>
          {onRename && (
            <Button icon="edit" variant="quiet" onClick={onRename}>
              {t.householdRename}
            </Button>
          )}
        </div>
      </div>
      <svg aria-hidden="true" viewBox="0 0 320 200">
        <circle fill="var(--color-peach)" cx="224" cy="67" r="42" />
        <path
          fill="var(--color-sage)"
          d="M0 200Q72 86 179 135Q246 103 320 90V200Z"
        />
        <path
          fill="var(--color-ink)"
          d="M64 149Q33 147 62 62Q90 144 64 149M266 138Q230 127 267 43Q296 128 266 138M299 142Q279 134 299 85Q319 138 299 142"
        />
        <path fill="var(--color-ivory)" d="M93 158V96L146 48L199 96V158Z" />
        <path
          fill="var(--color-peach)"
          d="M199 158V96L146 48H202L253 96V158Z"
        />
        <path
          fill="var(--color-ink)"
          d="M86 94L146 39H206L264 99H196L146 53L92 103ZM130 158V128a16 16 0 0 1 32 0V158ZM219 112h15v20h-15Z"
        />
        <circle cx="146" cy="86" r="9" fill="var(--color-green)" />
        <path fill="var(--color-green)" d="M0 194Q112 117 320 165V200H0Z" />
        <path
          fill="var(--color-ivory)"
          d="M132 151Q205 165 160 200H243Q222 158 157 150Z"
        />
        <path
          fill="var(--color-ink)"
          d="M0 200Q89 155 160 200ZM204 200Q268 134 320 136V200Z"
        />
      </svg>
    </section>
  );
}
