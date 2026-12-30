import { Button, Field, PasswordField } from "@amuniva/ui";
import { useEffect, useRef, useState } from "react";
import { QRCodeSVG } from "qrcode.react";
import { useQueryClient } from "@tanstack/react-query";
import { login, verify } from "./lib/commands";
import { useI18n, useTitle } from "./lib/i18n";
import { me } from "./lib/queries";
import { RequestError } from "./lib/request-error";
import { RetryWait } from "./lib/retry-wait";
import { useCommand } from "./lib/use-command";

export function Login() {
  const [codes, setCodes] = useState<string[]>([]);
  const { t } = useI18n();
  const client = useQueryClient();
  const [step, setStep] = useState<{ secret?: string; email: string }>();
  useTitle(
    codes.length
      ? t.codes
      : step
        ? step.secret
          ? t.enroll
          : t.factor
        : t.login,
  );
  const form = useRef<HTMLFormElement>(null);
  const title = useRef<HTMLHeadingElement>(null);
  const view = codes.length ? "codes" : step ? (step.secret ?? "code") : "";
  const previous = useRef(view);
  useEffect(() => {
    if (previous.current === view) return;
    previous.current = view;
    title.current?.focus();
  }, [view]);
  const submit = useCommand(
    async () => {
      const data = new FormData(form.current!);
      const email = step?.email ?? String(data.get("email"));
      const result = step
        ? await verify(String(data.get("code")).trim())
        : await login(email, String(data.get("password")));
      if (!step || result.secret) {
        setStep({ email, secret: result.secret });
        return;
      }
      if (result.codes) {
        setStep(undefined);
        setCodes(result.codes);
        return;
      }
      await client.invalidateQueries({ queryKey: me.queryKey });
    },
    () => form.current?.reset(),
  );
  useEffect(() => {
    if (!codes.length && !step) return;
    const timer = setTimeout(() => {
      setStep(undefined);
      setCodes([]);
      void client.invalidateQueries({ queryKey: me.queryKey });
    }, 300000);
    return () => clearTimeout(timer);
  }, [client, codes, step]);
  if (codes.length)
    return (
      <section className="access">
        <h1 ref={title} tabIndex={-1}>
          {t.codes}
        </h1>
        <p>{t.once}</p>
        <ul className="codes">
          {codes.map((code) => (
            <li key={code}>
              <code>{code}</code>
            </li>
          ))}
        </ul>
        <Button
          onClick={() => {
            setCodes([]);
            void client.invalidateQueries({ queryKey: me.queryKey });
          }}
        >
          {t.saved}
        </Button>
      </section>
    );
  return (
    <section className="access">
      <h1 ref={title} tabIndex={-1}>
        {step ? (step.secret ? t.enroll : t.factor) : t.login}
      </h1>
      {step?.secret && (
        <>
          <p>{t.instructions}</p>
          <QRCodeSVG
            aria-hidden="true"
            size={192}
            marginSize={4}
            value={
              "otpauth://totp/Amuniva%20Console:" +
              encodeURIComponent(step.email) +
              "?issuer=Amuniva%20Console&secret=" +
              step.secret
            }
          />
          <code>{step.secret}</code>
        </>
      )}
      <form
        ref={form}
        key={step?.secret ? "enroll" : step ? "verify" : "login"}
        onSubmit={(event) => {
          event.preventDefault();
          if (!submit.wait.blocked) submit.mutate();
        }}
      >
        {step ? (
          <Field
            name="code"
            label={step.secret ? t.code : t.alt}
            inputMode={step.secret ? "numeric" : "text"}
            autoComplete="one-time-code"
            required
            minLength={6}
            maxLength={step.secret ? 6 : 26}
          />
        ) : (
          <>
            <Field
              name="email"
              label={t.email}
              type="email"
              autoComplete="username"
              required
            />
            <PasswordField
              name="password"
              label={t.password}
              showPasswordLabel={t.show}
              hidePasswordLabel={t.hide}
              autoComplete="current-password"
              required
            />
          </>
        )}
        <RequestError error={submit.error} />
        <RetryWait seconds={submit.wait.seconds} />
        <Button
          busy={submit.isPending}
          disabled={submit.wait.blocked}
          type="submit"
        >
          {step ? t.verify : t.next}
        </Button>
        {step && (
          <Button
            disabled={submit.isPending}
            variant="quiet"
            onClick={() => {
              submit.reset();
              setStep(undefined);
            }}
          >
            {t.restart}
          </Button>
        )}
      </form>
    </section>
  );
}
