import { verificationResendKey } from "./lib/queries/session";
import { Link, useNavigate, useRouter } from "@tanstack/react-router";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import {
  Alert,
  Button,
  Field,
  Icon,
  LoadingState,
  PasswordField,
} from "@amuniva/ui";
import { lazy, Suspense, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { hasSession, postAuth } from "./lib/api";
import { RequestError } from "./lib/request-error";
import { errorMessage } from "./lib/errors";
import { PageHeader } from "./layout/page-header";
import { BackLink } from "./layout/back-link";
import { useI18n } from "./lib/i18n";
import type { Message } from "./lib/messages";
import { RetryWait, useRetryWait } from "./lib/retry-wait";
import { isUnauthenticated } from "./lib/profile";
import { publishRevocation } from "./lib/household-revocation";
import { clearSessionCache } from "./lib/session-cache";

const LegalCheckbox = lazy(() => import("./layout/legal-checkbox"));

const LoginCode = lazy(() =>
  import("./login-code").then(({ LoginCode }) => ({ default: LoginCode })),
);

const forms = {
  login: {
    title: "login",
    intro: "loginIntro",
    submit: "login",
    endpoint: "login",
    fields: ["email", "password"],
  },
  register: {
    title: "register",
    intro: "registerIntro",
    submit: "register",
    endpoint: "register",
    fields: ["email", "password"],
    success: "registered",
    resultTitle: "checkMail",
  },
  forgot: {
    title: "forgotTitle",
    intro: "forgotIntro",
    submit: "sendLink",
    endpoint: "password-reset/request",
    fields: ["email"],
    success: "recoverySent",
    resultTitle: "checkMail",
  },
  verify: {
    title: "verify",
    intro: "verifyIntro",
    submit: "verify",
    endpoint: "email-verification/confirm",
    fields: [],
    success: "verified",
    resultTitle: "verifiedEmail",
  },
  reset: {
    title: "reset",
    intro: "resetIntro",
    submit: "reset",
    endpoint: "password-reset/confirm",
    fields: ["newPassword"],
    success: "resetDone",
    resultTitle: "passwordUpdated",
  },
} as const;

type Mode = keyof typeof forms;
type FieldName = "email" | "password" | "newPassword" | "confirmPassword";
type PasswordFieldName = "password" | "newPassword";

const confirmFor: Partial<Record<Mode, PasswordFieldName>> = {
  register: "password",
  reset: "newPassword",
};

function validateField(
  input: HTMLInputElement,
  mode: Mode,
): Message | undefined {
  const { value, name } = input;
  if (!value || (name === "email" && !value.trim())) return "required";
  if (name === "email") {
    const email = value.trim().normalize("NFC");
    if (!/^[^@\s]+@[^@\s]+$/u.test(email) || [...email].length > 254)
      return "invalidEmail";
    return;
  }
  const length = [...value].length;
  if (mode !== "login" && length < 12) return "passwordTooShort";
  if (length > 128 || new TextEncoder().encode(value).length > 512)
    return "passwordTooLong";
}

export function AuthPage({
  mode,
  getToken,
  clearToken,
  redirectTo,
  onSignedIn,
}: {
  mode: Mode;
  getToken?: () => string | undefined;
  clearToken?: () => void;
  redirectTo?: "/household-invitations";
  onSignedIn?: () => void;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const router = useRouter();
  const queryClient = useQueryClient();
  const form = forms[mode];
  const submitting = useRef(false);
  const [busy, setBusy] = useState(false);
  const [challengeEmail, setChallengeEmail] = useState<string>();
  const [done, setDone] = useState(false);
  const [submittedEmail, setSubmittedEmail] = useState<string>();
  const [failure, setFailure] = useState<Message>();
  const [visibilityReset, setVisibilityReset] = useState(0);
  const retryWait = useRetryWait();
  const [legalInvalid, setLegalInvalid] = useState(false);
  const [fieldErrors, setFieldErrors] = useState<
    Partial<Record<FieldName, Message>>
  >({});
  const linkRequired = mode === "verify" || mode === "reset";
  const missingLink = linkRequired && !getToken?.() && !done;

  async function signedIn() {
    await clearSessionCache(queryClient);
    router.clearCache();
    publishRevocation(null);
    if (onSignedIn) onSignedIn();
    else await navigate({ to: redirectTo ?? "/app", replace: true });
  }
  if (mode === "login" && challengeEmail)
    return (
      <Suspense fallback={<LoadingState layout="form" label={t.loading} />}>
        <LoginCode
          email={challengeEmail}
          onSuccess={signedIn}
          onBack={() => setChallengeEmail(undefined)}
        />
      </Suspense>
    );
  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    const token = getToken?.();
    if (submitting.current || retryWait.blocked || (linkRequired && !token))
      return;
    retryWait.clear();
    setVisibilityReset((current) => current + 1);
    const element = event.currentTarget;
    const fields = element.elements;
    const payload: Record<string, string> = {};
    const errors: Partial<Record<FieldName, Message>> = {};
    let firstInvalid: HTMLInputElement | undefined;
    for (const name of form.fields) {
      const input = fields.namedItem(name) as HTMLInputElement;
      const error = validateField(input, mode);
      if (error) {
        errors[name] = error;
        firstInvalid ??= input;
      }
      payload[name] = name === "email" ? input.value.trim() : input.value;
    }
    const confirmTarget = confirmFor[mode];
    if (confirmTarget) {
      const confirm = fields.namedItem("confirmPassword") as HTMLInputElement;
      const passwordInput = fields.namedItem(confirmTarget) as HTMLInputElement;
      const error = !confirm.value
        ? "required"
        : confirm.value !== passwordInput.value
          ? "passwordsMismatch"
          : undefined;
      if (error) {
        errors.confirmPassword = error;
        firstInvalid ??= confirm;
      }
    }
    setFieldErrors(errors);
    setFailure(undefined);
    if (mode === "register") {
      const checkbox = fields.namedItem("acceptedLegalVersion");
      if (!(checkbox instanceof HTMLInputElement)) return firstInvalid?.focus();
      setLegalInvalid(!checkbox.checked);
      if (!checkbox.checked) firstInvalid ??= checkbox;
      else payload.acceptedLegalVersion = checkbox.value;
    }
    if (firstInvalid) {
      firstInvalid.focus();
      return;
    }
    if (linkRequired && token) payload.token = token;
    submitting.current = true;
    setBusy(true);
    try {
      const status = await postAuth(form.endpoint, payload);
      element.reset();
      if (mode === "login" && status === 202) {
        setChallengeEmail(payload.email);
        return;
      }
      clearToken?.();
      if (mode === "register" && payload.email)
        setSubmittedEmail(payload.email);
      if (mode === "reset") {
        await clearSessionCache(queryClient);
        router.clearCache();
        publishRevocation(null);
      }
      if (mode === "login") await signedIn();
      else setDone(true);
    } catch (error) {
      retryWait.block(error);
      const message = errorMessage(error);
      if (message === "invalidLink") clearToken?.();
      setFailure(message);
    } finally {
      submitting.current = false;
      setBusy(false);
    }
  }

  if (mode === "verify" && !getToken?.() && !failure && !done) {
    return (
      <>
        <VerificationRequestForm standalone />
        <div className="auth-links">
          <BackLink destination="login" />
        </div>
      </>
    );
  }

  const error = missingLink ? "invalidLink" : failure;
  const title = missingLink
    ? "linkUnavailable"
    : done && "resultTitle" in form
      ? form.resultTitle
      : form.title;
  const successText =
    done && "success" in form
      ? mode === "register" && submittedEmail
        ? t.registered.replace("{email}", submittedEmail)
        : t[form.success]
      : undefined;
  return (
    <>
      <PageHeader key={title}>{t[title]}</PageHeader>
      {!done && !missingLink && (
        <p className="page-description">
          {redirectTo ? t.invitationSignIn : t[form.intro]}
        </p>
      )}
      <Alert>{error && !retryWait.wait ? t[error] : undefined}</Alert>
      <RetryWait wait={retryWait.wait} />
      <Alert tone="success">{successText}</Alert>
      {mode === "register" && done && submittedEmail && (
        <RegisteredVerificationResend email={submittedEmail} />
      )}
      {!done && !missingLink && (
        <form className="auth-form" noValidate onSubmit={submit}>
          {form.fields.map((name) => {
            const invalid = fieldErrors[name];
            const email = name === "email";
            if (email) {
              return (
                <Field
                  key={name}
                  name={name}
                  label={t.email}
                  required
                  type="text"
                  enterKeyHint={mode === "forgot" ? "done" : "next"}
                  inputMode="email"
                  spellCheck={false}
                  autoCapitalize="none"
                  autoComplete={mode === "forgot" ? "email" : "username"}
                  error={invalid ? t[invalid] : undefined}
                />
              );
            }
            return (
              <PasswordField
                key={name}
                name={name}
                label={t[name]}
                required
                spellCheck={false}
                autoCapitalize="none"
                enterKeyHint={confirmFor[mode] ? "next" : "done"}
                autoComplete={
                  mode === "login" ? "current-password" : "new-password"
                }
                hint={mode !== "login" ? t.passwordHint : undefined}
                error={invalid ? t[invalid] : undefined}
                resetKey={visibilityReset}
                showPasswordLabel={t.showPassword}
                hidePasswordLabel={t.hidePassword}
              />
            );
          })}
          {confirmFor[mode] && (
            <PasswordField
              name="confirmPassword"
              label={t.confirmPassword}
              required
              spellCheck={false}
              autoCapitalize="none"
              enterKeyHint="done"
              autoComplete="new-password"
              error={
                fieldErrors.confirmPassword
                  ? t[fieldErrors.confirmPassword]
                  : undefined
              }
              resetKey={visibilityReset}
              showPasswordLabel={t.showPassword}
              hidePasswordLabel={t.hidePassword}
            />
          )}
          {mode === "register" && (
            <Suspense fallback={<LoadingState label={t.loading} />}>
              <LegalCheckbox
                disabled={busy}
                invalid={legalInvalid}
                onChange={() => setLegalInvalid(false)}
              />
            </Suspense>
          )}
          <Button type="submit" busy={busy} disabled={retryWait.blocked}>
            {t[form.submit]}
            <Icon name={mode === "forgot" ? "mail" : "arrow"} />
          </Button>
          <span className="visually-hidden" role="status">
            {busy ? t.sending : ""}
          </span>
        </form>
      )}
      {mode === "reset" && missingLink && (
        <Link className="ui-button ui-button--primary" to="/forgot-password">
          <span className="ui-button__label">
            <Icon name="mail" />
            {t.sendLink}
          </span>
        </Link>
      )}
      {mode === "verify" && failure === "invalidLink" && <VerificationResend />}
      <div className="auth-links">
        {mode === "login" ? (
          <>
            <Link to="/forgot-password">
              <Icon name="lock" />
              {t.forgot}
            </Link>
            <div className="auth-register">
              {t.newHere}
              <Link to="/register">{t.register}</Link>
            </div>
          </>
        ) : (
          <BackLink destination="login" />
        )}
      </div>
    </>
  );
}

function useResendCountdown(durationMs: number) {
  const [deadline, setDeadline] = useState(() => Date.now() + durationMs);
  const [remaining, setRemaining] = useState(() =>
    Math.ceil(durationMs / 1000),
  );
  useEffect(() => {
    let timer: ReturnType<typeof setTimeout>;
    function tick(until: number) {
      const milliseconds = Math.max(0, until - Date.now());
      const next = Math.ceil(milliseconds / 1000);
      setRemaining(next);
      if (next > 0)
        timer = setTimeout(() => tick(until), milliseconds - (next - 1) * 1000);
    }
    tick(deadline);
    return () => clearTimeout(timer);
  }, [deadline]);

  function restart() {
    setDeadline(Date.now() + durationMs);
    setRemaining(Math.ceil(durationMs / 1000));
  }
  return { remaining, blocked: remaining > 0, restart };
}

function RegisteredVerificationResend({ email }: { email: string }) {
  const { t } = useI18n();
  const countdown = useResendCountdown(60_000);
  const retryWait = useRetryWait();
  const sending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [failure, setFailure] = useState<Message>();

  async function resend() {
    if (sending.current || retryWait.blocked || countdown.blocked) return;
    retryWait.clear();
    sending.current = true;
    setBusy(true);
    setFailure(undefined);
    try {
      await postAuth("email-verification/request", { email });
      setSent(true);
      countdown.restart();
    } catch (error) {
      retryWait.block(error);
      setFailure(errorMessage(error));
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  return (
    <>
      <div className="resend-verification">
        <p>{t.resendPrompt}</p>
        <Button
          variant="secondary"
          busy={busy}
          disabled={countdown.blocked || retryWait.blocked}
          onClick={() => void resend()}
        >
          {t.resendEmail}
        </Button>
        {countdown.blocked && (
          <p className="resend-countdown" aria-hidden="true">
            {t.resendCountdown.replace(
              "{seconds}",
              String(countdown.remaining),
            )}
          </p>
        )}
        <span className="visually-hidden" aria-live="polite" aria-atomic="true">
          {countdown.blocked
            ? t.resendCooldownAnnouncement
            : t.resendReadyAnnouncement}
        </span>
      </div>
      <Alert>{!retryWait.wait && (failure ? t[failure] : undefined)}</Alert>
      <RetryWait wait={retryWait.wait} />
      <Alert tone="success">
        {sent ? t.verificationRequestSent : undefined}
      </Alert>
    </>
  );
}

function VerificationRequestForm({
  standalone = false,
}: {
  standalone?: boolean;
}) {
  const { t } = useI18n();
  const submitting = useRef(false);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [failure, setFailure] = useState<Message>();
  const [fieldError, setFieldError] = useState<Message>();
  const retryWait = useRetryWait();

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitting.current || retryWait.blocked) return;
    retryWait.clear();
    const element = event.currentTarget;
    const input = element.elements.namedItem("email") as HTMLInputElement;
    const error = validateField(input, "verify");
    setFieldError(error);
    setFailure(undefined);
    if (error) {
      input.focus();
      return;
    }
    submitting.current = true;
    setBusy(true);
    try {
      await postAuth("email-verification/request", {
        email: input.value.trim(),
      });
      element.reset();
      setSent(true);
    } catch (error) {
      retryWait.block(error);
      setFailure(errorMessage(error));
    } finally {
      submitting.current = false;
      setBusy(false);
    }
  }

  return (
    <>
      {standalone && (
        <PageHeader key={sent ? "sent" : "request"}>
          {sent ? t.checkMail : t.verificationRequestTitle}
        </PageHeader>
      )}
      {standalone && !sent && (
        <p className="page-description">{t.verificationRequestIntro}</p>
      )}
      {!sent && (
        <form className="auth-form" noValidate onSubmit={submit}>
          <Field
            name="email"
            label={t.email}
            required
            type="text"
            inputMode="email"
            spellCheck={false}
            autoCapitalize="none"
            autoComplete="email"
            error={fieldError ? t[fieldError] : undefined}
          />
          <Button
            type="submit"
            icon="mail"
            busy={busy}
            disabled={retryWait.blocked}
          >
            {t.resendEmail}
          </Button>
        </form>
      )}
      <Alert>{!retryWait.wait && (failure ? t[failure] : undefined)}</Alert>
      <RetryWait wait={retryWait.wait} />
      <Alert tone="success">
        {sent ? t.verificationRequestSent : undefined}
      </Alert>
    </>
  );
}

export function VerificationResend({
  authenticated = false,
}: {
  authenticated?: boolean;
}) {
  const { t } = useI18n();
  const session = useQuery({
    queryKey: verificationResendKey,
    enabled: !authenticated,
    queryFn: ({ signal }) => hasSession(signal),
    retry: false,
    gcTime: 0,
  });
  const sending = useRef(false);
  const [busy, setBusy] = useState(false);
  const [sent, setSent] = useState(false);
  const [failure, setFailure] = useState<Message>();
  const retryWait = useRetryWait();

  async function resend() {
    if (sending.current || retryWait.blocked) return;
    retryWait.clear();
    sending.current = true;
    setBusy(true);
    setFailure(undefined);
    try {
      await postAuth("email-verification/resend", {});
      setSent(true);
    } catch (error) {
      retryWait.block(error);
      setFailure(errorMessage(error));
      if (isUnauthenticated(error) && !authenticated) await session.refetch();
    } finally {
      sending.current = false;
      setBusy(false);
    }
  }

  if (!authenticated && session.isLoading)
    return <LoadingState label={t.loading} />;
  if (!authenticated && session.isError)
    return (
      <RequestError
        error={session.error}
        busy={session.isFetching}
        onRetry={session.refetch}
      />
    );
  if (!authenticated && !session.data) return <VerificationRequestForm />;

  return (
    <>
      {!sent && (
        <Button
          variant="secondary"
          busy={busy}
          disabled={retryWait.blocked}
          onClick={() => void resend()}
        >
          {authenticated ? t.resendVerificationEmail : t.resendVerification}
        </Button>
      )}
      <Alert>{!retryWait.wait && (failure ? t[failure] : undefined)}</Alert>
      <RetryWait wait={retryWait.wait} />
      <Alert tone="success">{sent ? t.verificationResent : undefined}</Alert>
    </>
  );
}
