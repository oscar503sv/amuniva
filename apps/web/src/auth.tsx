import {
  Link,
  useLocation,
  useNavigate,
  useRouter,
} from "@tanstack/react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Alert, Button, Card, Field } from "@amuniva/ui";
import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { postAuth } from "./lib/api";
import { errorMessage } from "./lib/errors";
import { useI18n } from "./lib/i18n";
import type { Locale, Message } from "./lib/messages";
import { profileKey } from "./lib/profile";

export function Brand() {
  const { t } = useI18n();
  return (
    <span className="brand">
      <span className="brand-mark" aria-hidden="true" />
      {t.brand}
    </span>
  );
}

export function LanguageControl() {
  const { locale, setLocale, t } = useI18n();
  return (
    <select
      className="language"
      aria-label={t.language}
      value={locale}
      onChange={(event) => setLocale(event.target.value as Locale)}
    >
      <option value="es">{t.spanish}</option>
      <option value="en">{t.english}</option>
    </select>
  );
}

export function PublicLayout({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const pathname = useLocation({ select: (location) => location.pathname });
  return (
    <div className="public-layout">
      <header className="public-header">
        <Brand />
        <LanguageControl />
      </header>
      <main className="public-main">
        <div className="public-intro">
          <p className="tagline">{t.tagline}</p>
          <p>{t.intro}</p>
          <div className="brand-art" aria-hidden="true">
            <i />
            <i />
            <i />
          </div>
        </div>
        <Card key={pathname} className="public-card route-enter">
          {children}
        </Card>
      </main>
    </div>
  );
}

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
  },
  forgot: {
    title: "forgotTitle",
    intro: "forgotIntro",
    submit: "sendLink",
    endpoint: "password-reset/request",
    fields: ["email"],
    success: "recoverySent",
  },
  verify: {
    title: "verify",
    intro: "verifyIntro",
    submit: "verify",
    endpoint: "email-verification/confirm",
    fields: [],
    success: "verified",
  },
  reset: {
    title: "reset",
    intro: "resetIntro",
    submit: "reset",
    endpoint: "password-reset/confirm",
    fields: ["newPassword"],
    success: "resetDone",
  },
} as const;

type Mode = keyof typeof forms;
type FieldName = "email" | "password" | "newPassword";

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
  if (
    length < (mode === "login" ? 1 : 12) ||
    length > 128 ||
    new TextEncoder().encode(value).length > 512
  ) {
    return "invalidPassword";
  }
}

export function AuthPage({
  mode,
  token,
  clearToken,
}: {
  mode: Mode;
  token?: string;
  clearToken?: () => void;
}) {
  const { t } = useI18n();
  const navigate = useNavigate();
  const router = useRouter();
  const queryClient = useQueryClient();
  const form = forms[mode];
  const submitting = useRef(false);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    heading.current?.focus({ preventScroll: true });
  }, []);
  const [busy, setBusy] = useState(false);
  const [done, setDone] = useState(false);
  const [failure, setFailure] = useState<Message>();
  const [fieldErrors, setFieldErrors] = useState<
    Partial<Record<FieldName, Message>>
  >({});
  const linkRequired = mode === "verify" || mode === "reset";
  const missingLink = linkRequired && !token && !done;

  async function submit(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (submitting.current || missingLink) return;
    const element = event.currentTarget;
    const payload: Record<string, string> = {};
    const errors: Partial<Record<FieldName, Message>> = {};
    let firstInvalid: HTMLInputElement | undefined;
    for (const name of form.fields) {
      const input = element.elements.namedItem(name) as HTMLInputElement;
      const error = validateField(input, mode);
      if (error) {
        errors[name] = error;
        firstInvalid ??= input;
      }
      payload[name] = name === "email" ? input.value.trim() : input.value;
    }
    setFieldErrors(errors);
    setFailure(undefined);
    if (firstInvalid) {
      firstInvalid.focus();
      return;
    }
    if (linkRequired && token) payload.token = token;
    submitting.current = true;
    setBusy(true);
    try {
      await postAuth(form.endpoint, payload);
      element.reset();
      clearToken?.();
      if (mode === "login" || mode === "reset") {
        await queryClient.cancelQueries({ queryKey: profileKey });
        queryClient.removeQueries({ queryKey: profileKey });
        router.clearCache();
      }
      if (mode === "login") await navigate({ to: "/app", replace: true });
      else setDone(true);
    } catch (error) {
      setFailure(errorMessage(error));
    } finally {
      submitting.current = false;
      setBusy(false);
    }
  }

  const error = missingLink ? "invalidLink" : failure;
  return (
    <>
      <h1 ref={heading} tabIndex={-1}>
        {t[form.title]}
      </h1>
      <p className="page-description">{t[form.intro]}</p>
      <Alert>{error ? t[error] : undefined}</Alert>
      <Alert tone="success">
        {done && "success" in form ? t[form.success] : undefined}
      </Alert>
      {!done && !missingLink && (
        <form className="auth-form" noValidate onSubmit={submit}>
          {form.fields.map((name) => {
            const invalid = fieldErrors[name];
            const email = name === "email";
            return (
              <Field
                key={name}
                name={name}
                label={t[name]}
                required
                type={email ? "text" : "password"}
                inputMode={email ? "email" : undefined}
                spellCheck={email ? false : undefined}
                autoCapitalize={email ? "none" : undefined}
                autoComplete={
                  email
                    ? "email"
                    : mode === "login"
                      ? "current-password"
                      : "new-password"
                }
                hint={!email && mode !== "login" ? t.passwordHint : undefined}
                error={invalid ? t[invalid] : undefined}
              />
            );
          })}
          <Button type="submit" busy={busy}>
            {t[form.submit]}
          </Button>
          <span className="visually-hidden" role="status">
            {busy ? t.sending : ""}
          </span>
        </form>
      )}
      <div className="auth-links">
        {mode === "login" ? (
          <>
            <Link to="/forgot-password">{t.forgot}</Link>
            <Link to="/register">{t.register}</Link>
          </>
        ) : (
          <Link to="/login">{t.backLogin}</Link>
        )}
        {mode === "reset" && (missingLink || failure === "invalidLink") && (
          <Link to="/forgot-password">{t.sendLink}</Link>
        )}
      </div>
    </>
  );
}
