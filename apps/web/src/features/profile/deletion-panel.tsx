import { profileQuery } from "../../lib/profile";
import { plusQuery } from "../../lib/queries/plus";
import { noticeLabels } from "../../lib/catalogs/plus-notice";
import { legalContact } from "../../lib/legal";
import { Button, LoadingState, PasswordField } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useRouter } from "@tanstack/react-router";
import { useRef } from "react";
import { requestDeletion } from "../../lib/commands/security";
import { deletionBlocker } from "../../lib/errors";
import { publishRevocation } from "../../lib/household-revocation";
import { useI18n } from "../../lib/i18n";
import { deletionQuery, factorQuery } from "../../lib/queries/security";
import { RequestError } from "../../lib/request-error";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { clearSessionCache } from "../../lib/session-cache";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { FactorCode } from "./factor-panel";
import { securityCopy } from "./security-copy";
import { deletionCopy } from "./deletion-copy";

export function DeletionPanel({
  cancel,
  openExport,
  restricted = false,
}: {
  cancel: () => void;
  openExport: () => void;
  restricted?: boolean;
}) {
  const { locale, t } = useI18n();
  const copy = deletionCopy[locale];
  const client = useQueryClient();
  const router = useRouter();
  const form = useRef<HTMLFormElement>(null);
  const retry = useRetryWait();
  const factor = useQuery(factorQuery);
  const status = useQuery(deletionQuery);
  const billing =
    !restricted && !!client.getQueryData(profileQuery.queryKey)?.billingEnabled;
  const plan = useQuery({ ...plusQuery, enabled: billing });
  const mutation = useWriteMutation({
    gcTime: 0,
    mutationFn: async () => {
      if (!form.current) throw new Error("Form unavailable");
      const data = new FormData(form.current);
      await requestDeletion(client, {
        confirmation: "DELETE",
        currentPassword: String(data.get("currentPassword")),
        ...(data.has("code") ? { code: String(data.get("code")).trim() } : {}),
      });
    },
    onError: (error) => {
      retry.block(error);
      if (deletionBlocker(error)) void status.refetch();
    },
    onSuccess: async () => {
      form.current?.reset();
      publishRevocation(null, client);
      try {
        await router.navigate({ to: "/account-deletion", replace: true });
      } finally {
        await clearSessionCache(client);
        router.clearCache();
      }
    },
  });
  if (status.isError)
    return <RequestError error={status.error} onRetry={status.refetch} />;
  if (factor.isError)
    return <RequestError error={factor.error} onRetry={factor.refetch} />;
  if (status.isPending || factor.isPending)
    return <LoadingState layout="form" label={t.loading} />;
  if (status.data.blockers.length)
    return (
      <section className="security-panel">
        <h3>{copy.blockers}</h3>
        {status.data.blockers.includes("DELETION_LAST_OWNER") ? (
          <p>{t.deletionLastOwner}</p>
        ) : restricted ? (
          <p>
            {copy.help} <a href={"mailto:" + legalContact}>{legalContact}</a>
          </p>
        ) : (
          <>
            <ul>
              {status.data.blockers.map((code) => (
                <li key={code}>
                  {code === "DELETION_LAST_ADMIN" ? (
                    <Link to="/app/household">{t.deletionLastAdmin}</Link>
                  ) : code === "DELETION_TASK" ? (
                    <Link to="/app/inbox">{t.deletionTask}</Link>
                  ) : (
                    <Link to="/app" hash="former-balances">
                      {code === "DELETION_PAYMENT"
                        ? t.deletionPayment
                        : t.deletionBalance}
                    </Link>
                  )}
                </li>
              ))}
            </ul>
            <Link to="/app/household/balances">{t.householdSeeBalances}</Link>
          </>
        )}
      </section>
    );
  return (
    <form
      ref={form}
      className="security-panel deletion-panel"
      onSubmit={(event) => {
        event.preventDefault();
        if (retry.blocked || mutation.isPending) return;
        retry.clear();
        mutation.mutate();
      }}
    >
      <h3>{copy.title}</h3>
      <p>{copy.intro}</p>
      {billing && plan.data?.paid && <p>{noticeLabels[locale].lost}</p>}
      <p>{copy.shared}</p>
      <p>{copy.cancel}</p>
      <p>{copy.export}</p>
      <Button
        type="button"
        variant="secondary"
        icon="archive"
        aria-haspopup="dialog"
        disabled={mutation.isPending}
        onClick={() => {
          form.current?.reset();
          openExport();
        }}
      >
        {securityCopy[locale].data}
      </Button>
      <PasswordField
        label={securityCopy[locale].current}
        required
        name="currentPassword"
        autoComplete="current-password"
        readOnly={mutation.isPending}
        resetKey={mutation.submittedAt}
        showPasswordLabel={t.showPassword}
        hidePasswordLabel={t.hidePassword}
      />
      {factor.data.enabled && <FactorCode busy={mutation.isPending} />}
      <label>
        <input type="checkbox" required disabled={mutation.isPending} />{" "}
        {copy.confirm}
      </label>
      <div className="security-fields">
        <Button
          type="button"
          variant="secondary"
          onClick={cancel}
          disabled={mutation.isPending}
        >
          {securityCopy[locale].cancelFactor}
        </Button>
        <Button
          type="submit"
          variant="danger"
          busy={mutation.isPending}
          disabled={retry.blocked}
        >
          {copy.submit}
        </Button>
      </div>
      <RetryWait wait={retry.wait} />
      {mutation.isError && !retry.wait && (
        <RequestError
          error={mutation.error}
          onRetry={() => form.current?.requestSubmit()}
        />
      )}
    </form>
  );
}
