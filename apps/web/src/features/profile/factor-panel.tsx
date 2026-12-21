import { Alert, Button, Field, LoadingState, PasswordField } from "@amuniva/ui";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import { manageFactor, type FactorAction } from "../../lib/commands/totp";
import { errorStatus } from "../../lib/errors";
import { useI18n } from "../../lib/i18n";
import { activeSessionsQuery, factorQuery } from "../../lib/queries/security";
import { RequestError } from "../../lib/request-error";
import { RetryWait, useRetryWait } from "../../lib/retry-wait";
import { useWriteMutation } from "../../lib/use-write-mutation";
import { securityCopy } from "./security-copy";

const QR = lazy(() =>
  import("qrcode.react").then(({ QRCodeSVG }) => ({ default: QRCodeSVG })),
);

export function FactorCode({
  busy,
  confirm = false,
}: {
  busy: boolean;
  confirm?: boolean;
}) {
  const { t, locale } = useI18n();
  return (
    <Field
      name="code"
      required
      autoComplete="one-time-code"
      inputMode={confirm ? "numeric" : "text"}
      maxLength={confirm ? 6 : 26}
      pattern={confirm ? "[0-9]{6}" : "[0-9]{6}|[A-Za-z2-7]{26}"}
      label={confirm ? t.totpLabel : securityCopy[locale].factorCode}
      readOnly={busy}
      spellCheck={false}
    />
  );
}

export function FactorPanel({ email }: { email: string }) {
  const { t, locale } = useI18n();
  const copy = securityCopy[locale];
  const client = useQueryClient();
  const query = useQuery(factorQuery);
  const [mode, setMode] = useState<FactorAction>();
  const [secret, setSecret] = useState<string>();
  const [codes, setCodes] = useState<string[]>();
  const [disabled, setDisabled] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const notice = useRef<HTMLHeadingElement>(null);
  const retry = useRetryWait();
  const action = mode ?? "setup";
  const mutation = useWriteMutation({
    gcTime: 0,
    mutationFn: async () => {
      if (!form.current) return;
      const result = await manageFactor(
        client,
        action,
        new FormData(form.current),
      );
      form.current?.reset();
      if (result && "secret" in result) {
        setSecret(result.secret);
        setMode("confirm");
        return;
      }
      setSecret(undefined);
      setMode(undefined);
      setCodes(result?.codes);
      setDisabled(action === "disable");
      void client.invalidateQueries({ queryKey: factorQuery.queryKey });
      void client.invalidateQueries({ queryKey: activeSessionsQuery.queryKey });
    },
    onError: (error) => {
      retry.block(error);
      if (errorStatus(error) === 409) {
        setSecret(undefined);
        setMode(undefined);
        void client.invalidateQueries({ queryKey: factorQuery.queryKey });
      }
    },
  });
  useEffect(() => {
    if (codes) notice.current?.focus();
    else if (mode) form.current?.querySelector("input")?.focus();
  }, [codes, mode]);
  if (codes)
    return (
      <div className="security-panel">
        <h3 tabIndex={-1} ref={notice}>
          {copy.codesTitle}
        </h3>
        <p className="page-description">{copy.saveCodes}</p>
        <ul className="factor-codes">
          {codes.map((code) => (
            <li key={code}>
              <code>{code}</code>
            </li>
          ))}
        </ul>
        <Button onClick={() => setCodes(undefined)}>{copy.savedCodes}</Button>
      </div>
    );
  if (query.isPending) return <LoadingState layout="list" label={t.loading} />;
  if (query.isError)
    return <RequestError error={query.error} onRetry={query.refetch} />;
  const manage = query.data.enabled && !mode;
  return (
    <div className="security-panel">
      {manage ? (
        <>
          <p className="page-description">
            {copy.enabled}{" "}
            {copy.remaining.replace("{count}", String(query.data.remaining))}
          </p>
          <div className="factor-actions">
            {(["regenerate", "disable"] as const).map((option) => (
              <Button
                key={option}
                variant="secondary"
                onClick={() => {
                  mutation.reset();
                  setMode(option);
                }}
              >
                {copy[option]}
              </Button>
            ))}
          </div>
        </>
      ) : (
        <form
          ref={form}
          key={action}
          className="factor-form"
          onSubmit={(event) => {
            event.preventDefault();
            if (retry.blocked || mutation.isPending) return;
            retry.clear();
            setDisabled(false);
            mutation.mutate();
          }}
        >
          {disabled && <Alert tone="success">{copy.disabled}</Alert>}
          <p className="page-description">{copy.instructions[action]}</p>
          {secret && (
            <div className="factor-setup">
              <Suspense
                fallback={<LoadingState layout="list" label={t.loading} />}
              >
                <QR
                  value={`otpauth://totp/Amuniva:${encodeURIComponent(email)}?secret=${secret}&issuer=Amuniva&algorithm=SHA1&digits=6&period=30`}
                  size={212}
                  marginSize={4}
                  level="M"
                  title={copy.qr}
                  aria-label={copy.qr}
                />
              </Suspense>
              <div>
                <strong>{copy.manual}</strong>
                <code>{secret}</code>
              </div>
            </div>
          )}
          <div className="security-fields">
            {action !== "confirm" && (
              <PasswordField
                name="currentPassword"
                autoComplete="current-password"
                label={copy.current}
                showPasswordLabel={t.showPassword}
                hidePasswordLabel={t.hidePassword}
                required
                readOnly={mutation.isPending}
                resetKey={mutation.submittedAt}
              />
            )}
            {action !== "setup" && (
              <FactorCode
                busy={mutation.isPending}
                confirm={action === "confirm"}
              />
            )}
          </div>
          <div className="factor-actions">
            <Button
              type="submit"
              busy={mutation.isPending}
              disabled={retry.blocked}
            >
              {copy[action]}
            </Button>
            {mode && (
              <Button
                variant="quiet"
                disabled={mutation.isPending}
                onClick={() => {
                  setSecret(undefined);
                  setMode(undefined);
                  mutation.reset();
                }}
              >
                {copy.cancelFactor}
              </Button>
            )}
          </div>
        </form>
      )}
      <RetryWait wait={retry.wait} />
      {mutation.isError &&
        !retry.wait &&
        (errorStatus(mutation.error) === 409 ? (
          <Alert>{copy.lost}</Alert>
        ) : (
          <RequestError
            error={mutation.error}
            onRetry={() => form.current?.requestSubmit()}
          />
        ))}
    </div>
  );
}
