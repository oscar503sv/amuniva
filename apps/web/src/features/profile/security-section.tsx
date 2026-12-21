import {
  Alert,
  Button,
  Card,
  Field,
  Icon,
  LoadingState,
  PasswordField,
} from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useId, useRef, useState } from "react";
import { changeSecurity, revokeSession } from "../../lib/commands/security";
import { useI18n } from "../../lib/i18n";
import { FactorPanel, FactorCode } from "./factor-panel";
import { activeSessionsQuery, factorQuery } from "../../lib/queries/security";
import { RequestError } from "../../lib/request-error";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { securityCopy } from "./security-copy";
import { DeletionPanel } from "./deletion-panel";
import { deletionCopy } from "./deletion-copy";

const ExportDialog = lazy(() => import("./export-dialog"));

type Panel = "delete" | "factor" | "password" | "email" | "sessions";

export function SecuritySection({
  timeZone,
  email,
}: { timeZone: string; email: string } | { timeZone?: never; email?: never }) {
  const { locale, t } = useI18n();
  const [exportOpen, setExportOpen] = useState(false);
  const retry = useRetryWait(86400);
  const labels = securityCopy[locale];
  const [panel, setPanel] = useState<Panel>();
  const id = useId();
  return (
    <Card className="profile-section profile-security">
      <h2>
        <Icon name="lock" />
        {labels.title}
      </h2>
      <ul className="security-actions">
        {(
          [
            ["password", "lock"],
            ["email", "mail"],
            ["factor", "lock"],
            ["sessions", "clock"],
          ] as const
        )
          .filter(([key]) => email !== undefined || key === "password")
          .map(([key, icon]) => (
            <li key={key}>
              <Button
                variant="secondary"
                icon={icon}
                aria-expanded={panel === key}
                aria-controls={id}
                onClick={() => setPanel(panel === key ? undefined : key)}
              >
                {labels[key]}
              </Button>
            </li>
          ))}
        <li>
          <Button
            className="export-trigger"
            variant="secondary"
            icon="archive"
            aria-haspopup="dialog"
            onClick={() => {
              setPanel(undefined);
              setExportOpen(true);
            }}
          >
            {labels.data}
          </Button>
        </li>
        <li>
          <Button
            variant="secondary"
            aria-expanded={panel === "delete"}
            aria-controls={id}
            onClick={() => setPanel(panel === "delete" ? undefined : "delete")}
          >
            {deletionCopy[locale].title}
          </Button>
        </li>
      </ul>
      {exportOpen && (
        <Suspense fallback={<LoadingState label={t.loading} layout="list" />}>
          <ExportDialog retry={retry} onClose={() => setExportOpen(false)} />
        </Suspense>
      )}
      <div id={id} hidden={!panel}>
        {panel === "delete" ? (
          <DeletionPanel
            restricted={email === undefined}
            cancel={() => setPanel(undefined)}
            openExport={() => setExportOpen(true)}
          />
        ) : panel === "factor" && email !== undefined ? (
          <FactorPanel email={email} />
        ) : panel === "sessions" && timeZone !== undefined ? (
          <Sessions timeZone={timeZone} />
        ) : (
          (panel === "email" || panel === "password") && (
            <SecurityForm key={panel} mode={panel} />
          )
        )}
      </div>
    </Card>
  );
}

function SecurityForm({ mode }: { mode: "password" | "email" }) {
  const { locale, t } = useI18n();
  const labels = securityCopy[locale];
  const password = mode === "password";
  const factor = useQuery(factorQuery);
  const client = useQueryClient();
  const form = useRef<HTMLFormElement>(null);
  const retry = useRetryWait();
  const [invalid, setInvalid] = useState<
    "passwordTooShort" | "passwordTooLong"
  >();
  const mutation = useWriteMutation({
    gcTime: 0,
    mutationFn: async () => {
      if (!form.current) return;
      const data = new FormData(form.current);
      const currentPassword = String(data.get("currentPassword"));
      const proof = data.has("code")
        ? { code: String(data.get("code")).trim() }
        : {};
      await changeSecurity(
        client,
        password
          ? {
              currentPassword,
              ...proof,
              newPassword: String(data.get("newPassword")),
            }
          : {
              currentPassword,
              ...proof,
              newEmail: String(data.get("newEmail")).trim(),
            },
      );
    },
    onError: retry.block,
    onSuccess: () => {
      form.current?.reset();
      if (password)
        void client.invalidateQueries({
          queryKey: activeSessionsQuery.queryKey,
        });
    },
  });
  const toggle = {
    showPasswordLabel: t.showPassword,
    hidePasswordLabel: t.hidePassword,
    readOnly: mutation.isPending,
    resetKey: mutation.submittedAt,
    required: true,
  };
  return (
    <form
      ref={form}
      className="security-panel"
      onSubmit={(event) => {
        event.preventDefault();
        if (retry.blocked || mutation.isPending) return;
        const next = event.currentTarget.elements.namedItem(
          "newPassword",
        ) as HTMLInputElement | null;
        if (next) {
          const length = [...next.value].length;
          if (length < 12 || length > 128) {
            setInvalid(length < 12 ? "passwordTooShort" : "passwordTooLong");
            next.focus();
            return;
          }
        }
        retry.clear();
        mutation.mutate();
      }}
      onChange={() => {
        setInvalid(undefined);
        if (!mutation.isPending) mutation.reset();
      }}
    >
      <p className="page-description">
        {password ? labels.passwordNote : labels.emailNote}
      </p>
      <div className="security-fields">
        <PasswordField
          {...toggle}
          name="currentPassword"
          autoComplete="current-password"
          label={labels.current}
        />
        {password ? (
          <PasswordField
            {...toggle}
            label={t.newPassword}
            name="newPassword"
            autoComplete="new-password"
            hint={t.passwordHint}
            error={invalid && t[invalid]}
          />
        ) : (
          <Field
            type="email"
            autoComplete="email"
            name="newEmail"
            label={labels.newEmail}
            required
            readOnly={mutation.isPending}
          />
        )}
        {factor.data?.enabled && <FactorCode busy={mutation.isPending} />}
      </div>
      {factor.isError && (
        <RequestError error={factor.error} onRetry={factor.refetch} />
      )}
      <Button type="submit" disabled={retry.blocked} busy={mutation.isPending}>
        {password ? labels.updatePassword : t.sendLink}
      </Button>
      <RetryWait wait={retry.wait} />
      {mutation.isError && !retry.wait && (
        <RequestError
          error={mutation.error}
          onRetry={() => form.current?.requestSubmit()}
        />
      )}
      <Alert tone="success">
        {mutation.isSuccess
          ? password
            ? labels.passwordDone
            : labels.sent
          : undefined}
      </Alert>
    </form>
  );
}

function Sessions({ timeZone }: { timeZone: string }) {
  const { locale, t } = useI18n();
  const labels = securityCopy[locale];
  const query = useQuery(activeSessionsQuery);
  const client = useQueryClient();
  const retry = useRetryWait();
  const revoke = useWriteMutation({
    mutationFn: revokeSession,
    onError: retry.block,
    onSuccess: () =>
      client.invalidateQueries({ queryKey: activeSessionsQuery.queryKey }),
  });
  function end(id: string) {
    if (retry.blocked) return;
    retry.clear();
    revoke.mutate(id);
  }
  if (query.isPending) return <LoadingState layout="list" label={t.loading} />;
  if (query.isError)
    return <RequestError error={query.error} onRetry={query.refetch} />;
  const format = new Intl.DateTimeFormat(locale, {
    timeZone,
    dateStyle: "medium",
    timeStyle: "short",
  });
  const busy = retry.blocked || revoke.isPending;
  return (
    <div className="security-panel">
      <p className="page-description">{labels.privacy}</p>
      <ul className="security-sessions">
        {query.data.map((session) => {
          const browser =
            session.browser === "Other" ? labels.other : session.browser;
          const start = format.format(new Date(session.createdAt));
          return (
            <li key={session.id}>
              <div>
                <strong>{browser}</strong>
                <p>
                  {labels.created} ·{" "}
                  <time dateTime={session.createdAt}>{start}</time>
                </p>
                <p>
                  {labels.last} ·{" "}
                  <time dateTime={session.lastSeenAt}>
                    {format.format(new Date(session.lastSeenAt))}
                  </time>
                </p>
              </div>
              {session.current ? (
                <span className="security-current">
                  <Icon name="check" />
                  {labels.thisSession}
                </span>
              ) : (
                <Button
                  icon="logout"
                  variant="quiet"
                  disabled={busy}
                  aria-label={t.logout + " · " + browser + " · " + start}
                  onClick={() => end(session.id)}
                >
                  {t.logout}
                </Button>
              )}
            </li>
          );
        })}
      </ul>
      {query.data.some((session) => !session.current) && (
        <Button
          variant="secondary"
          disabled={busy}
          onClick={() => end("others")}
        >
          {labels.endOthers}
        </Button>
      )}
      <RetryWait wait={retry.wait} />
      {revoke.isError && !retry.wait && (
        <RequestError
          error={revoke.error}
          onRetry={() => end(revoke.variables)}
        />
      )}
      <Alert tone="success">
        {revoke.isSuccess
          ? revoke.variables === "others"
            ? labels.endedOthers
            : labels.ended
          : undefined}
      </Alert>
    </div>
  );
}
