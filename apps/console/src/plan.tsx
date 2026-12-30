import { Button, Field } from "@amuniva/ui";
import { useState, type ReactNode } from "react";
import type { ApiSchemas } from "@amuniva/api-client";
import { useReveal } from "./common";
import { useCommand } from "./lib/use-command";
import { changePlan } from "./lib/commands/plans";
import { useI18n } from "./lib/i18n";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";

export default function Plan({
  record,
  profile,
  refresh,
  children,
}: {
  record: ApiSchemas["ConsoleUser"] | ApiSchemas["ConsoleHousehold"];
  profile?: ApiSchemas["ConsoleProfile"] | null;
  refresh: (id: string, household: boolean) => void;
  children?: ReactNode;
}) {
  const { t, locale } = useI18n();
  const [confirm, setConfirm] = useState(false);
  const { panel, origin } = useReveal<HTMLButtonElement>(confirm);
  const household = "householdId" in record;
  const id = household ? record.householdId : record.userId;
  const { name, enforced, grantId, expiresAt } = record.plan;
  const own = household
    ? record.members.some(
        (member) =>
          member.status === "ACTIVE" && member.userId === profile?.userId,
      )
    : profile?.userId === id;
  const canWrite =
    profile?.permissions.includes("plans.manage") &&
    (household || record.status !== "CLOSED") &&
    (!own || profile.role === "Owner");
  const command = useCommand(changePlan, () => {
    setConfirm(false);
    refresh(id, household);
  });
  const blocked = command.isPending || command.wait.blocked;
  const action = grantId ? t.revokePlus : t.grantPlus;
  return (
    <>
      <div className="heading record-plan">
        <p>
          <strong>
            {t.plan} · {t[name]}
          </strong>
          {enforced ? t.enforced : t.unenforced}
          {grantId && (
            <>
              {" "}
              ·{" "}
              {expiresAt ? (
                <time dateTime={expiresAt}>
                  {t.until} {new Date(expiresAt).toLocaleString(locale)}
                </time>
              ) : (
                t.indefinite
              )}
            </>
          )}
        </p>
        <div className="choices">
          {children}
          {canWrite && !confirm && (
            <Button
              ref={origin}
              variant="secondary"
              onClick={() => setConfirm(true)}
            >
              {action}
            </Button>
          )}
        </div>
      </div>
      {canWrite && confirm && (
        <form
          onSubmit={(e) => {
            e.preventDefault();
            if (blocked) return;
            const data = new FormData(e.currentTarget);
            const date = data.get("expiresAt");
            command.mutate({
              id,
              household,
              grantId,
              reason: String(data.get("reason")).trim(),
              expiresAt: date
                ? new Date(String(date)).toISOString()
                : undefined,
            });
          }}
        >
          <h3 ref={panel} tabIndex={-1}>
            {action} · {household ? record.name : record.email}
          </h3>
          <Field
            name="reason"
            label={t.reason}
            hint={t.reasonHint}
            autoComplete="off"
            required
            minLength={3}
            maxLength={120}
            pattern="[^@]+"
          />
          {!grantId && (
            <Field name="expiresAt" type="datetime-local" label={t.expiry} />
          )}
          <div className="choices">
            <Button
              type="submit"
              variant={grantId ? "danger" : "primary"}
              disabled={blocked}
            >
              {t.confirmAction}
            </Button>
            <Button
              variant="quiet"
              disabled={command.isPending}
              onClick={() => {
                setConfirm(false);
                command.reset();
              }}
            >
              {t.cancel}
            </Button>
          </div>
          <RequestError error={command.error} />
          <RetryWait seconds={command.wait.seconds} />
        </form>
      )}
    </>
  );
}
