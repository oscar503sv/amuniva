import { Button, Field, Icon } from "@amuniva/ui";
import { useEffect, useRef, useState } from "react";
import { PageHeader } from "./layout/page-header";
import { verifyLogin } from "./lib/commands/login";
import { useI18n } from "./lib/i18n";
import { RequestError } from "./lib/request-error";
import { RetryWait, useRetryWait } from "./lib/retry-wait";
import { useWriteMutation } from "./lib/use-write-mutation";

export function LoginCode({
  email,
  onSuccess,
  onBack,
}: {
  email: string;
  onSuccess: () => Promise<void>;
  onBack: () => void;
}) {
  const { t } = useI18n();
  const [recovery, setRecovery] = useState(false);
  const form = useRef<HTMLFormElement>(null);
  const retry = useRetryWait();
  const mutation = useWriteMutation({
    gcTime: 0,
    mutationFn: async () => {
      const input = form.current?.elements.namedItem(
        "code",
      ) as HTMLInputElement;
      await verifyLogin(email, input.value.trim());
      input.value = "";
    },
    onError: retry.block,
    onSuccess,
  });
  useEffect(() => {
    form.current?.querySelector("input")?.focus();
  }, [recovery]);
  return (
    <>
      <PageHeader>{t.twoStep}</PageHeader>
      <p className="page-description">
        {recovery ? t.recoveryIntro : t.totpIntro}
      </p>
      <form
        ref={form}
        className="auth-form"
        onSubmit={(event) => {
          event.preventDefault();
          if (retry.blocked || mutation.isPending) return;
          retry.clear();
          mutation.mutate();
        }}
      >
        <Field
          key={String(recovery)}
          name="code"
          label={recovery ? t.recoveryLabel : t.totpLabel}
          autoComplete="one-time-code"
          inputMode={recovery ? "text" : "numeric"}
          maxLength={recovery ? 26 : 6}
          pattern={recovery ? "[A-Za-z2-7]{26}" : "[0-9]{6}"}
          required
          readOnly={mutation.isPending}
          spellCheck={false}
        />
        <RetryWait wait={retry.wait} />
        {mutation.isError && !retry.wait && (
          <RequestError
            error={mutation.error}
            fallback="invalidCode"
            onRetry={() => form.current?.requestSubmit()}
          />
        )}
        <Button
          type="submit"
          disabled={retry.blocked}
          busy={mutation.isPending}
        >
          {t.login}
          <Icon name="arrow" />
        </Button>
      </form>
      <div className="auth-links">
        <Button
          variant="quiet"
          disabled={mutation.isPending}
          onClick={() => {
            mutation.reset();
            setRecovery(!recovery);
          }}
        >
          {recovery ? t.useApp : t.useRecovery}
        </Button>
        <Button
          variant="quiet"
          icon="previous"
          disabled={mutation.isPending}
          onClick={onBack}
        >
          {t.backLogin}
        </Button>
      </div>
    </>
  );
}
