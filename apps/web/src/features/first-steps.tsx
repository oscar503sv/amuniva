import { Button, Card, Icon } from "@amuniva/ui";
import type { ApiSchemas } from "@amuniva/api-client";
import { Link } from "@tanstack/react-router";
import { firstSteps } from "../lib/catalogs/first-steps";
import { useI18n } from "../lib/i18n";
import { isLoanAccountType } from "./loans";
import { isReceivableAccountType } from "./receivables";
import "./first-steps.css";

export default function FirstSteps({
  accounts,
  movement,
  budget,
  household,
  onHide,
}: {
  accounts: ApiSchemas["Account"][];
  movement: boolean;
  budget: boolean;
  household: boolean;
  onHide: () => void;
}) {
  const { locale } = useI18n();
  const text = firstSteps[locale];
  const account = accounts.length > 0;
  const canRecord = accounts.some(
    ({ status, type }) =>
      status === "ACTIVE" &&
      !isLoanAccountType(type) &&
      !isReceivableAccountType(type),
  );
  const steps = [
    {
      title: text.account,
      done: account,
      hint: !account && text.accountHint,
      action: text.add,
      to: "/app/accounts",
    },
    {
      title: text.movement,
      done: movement,
      hint: !movement && !canRecord && text.blocked,
      action: canRecord && text.record,
      to: "/app/movements/new",
    },
    { title: text.budget, done: budget, action: text.plan, to: "/app/budgets" },
    {
      title: text.household,
      done: household,
      optional: true,
      hint: text.private,
      action: text.visit,
      to: "/app/household",
    },
  ] as const;
  const next = steps.find(
    (step) => !step.done && step.action && !("optional" in step),
  );
  return (
    <Card className="first-steps">
      <section aria-labelledby="first-steps-title">
        <div className="overview-heading">
          <h3 id="first-steps-title">{text.title}</h3>
          <Button variant="quiet" aria-label={text.hideLabel} onClick={onHide}>
            {text.hide}
          </Button>
        </div>
        <ol>
          {steps.map((step, index) => (
            <li
              key={step.to}
              aria-current={step === next ? "step" : undefined}
              data-done={step.done}
            >
              <span className="first-steps__mark" aria-hidden="true">
                {step.done ? <Icon name="check" /> : index + 1}
              </span>
              <div>
                <small>
                  {"optional" in step && text.optional + " · "}
                  {step.done
                    ? text.done
                    : step === next
                      ? text.next
                      : text.pending}
                </small>
                <strong>{step.title}</strong>
                {"hint" in step && step.hint && <p>{step.hint}</p>}
              </div>
              {!step.done && step.action && (
                <Link
                  to={step.to}
                  className={
                    step === next
                      ? "ui-button ui-button--primary"
                      : "budget-link"
                  }
                >
                  <span className="ui-button__label">
                    {step.action}
                    <Icon name="arrow" />
                  </span>
                </Link>
              )}
            </li>
          ))}
        </ol>
      </section>
    </Card>
  );
}
