import { Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "./lib/i18n";
import { useEffect, useRef, type ReactNode } from "react";

export function BackLink({ destination }: { destination: "/" }) {
  const { t } = useI18n();
  return (
    <Link className="back" to={destination}>
      <Icon name="previous" />
      {t.back}
    </Link>
  );
}
// Opening an inline form removes its trigger, and closing it removes the form.
// Keep keyboard and screen reader users at the place that replaced it.
export function useReveal<T extends HTMLElement>(open: unknown) {
  const panel = useRef<HTMLHeadingElement>(null);
  const origin = useRef<T>(null);
  const previous = useRef(open);
  useEffect(() => {
    if (previous.current === open) return;
    previous.current = open;
    (open ? panel : origin).current?.focus();
  }, [open]);
  return { panel, origin };
}
export function State({
  value,
  children,
}: {
  value: string;
  children: ReactNode;
}) {
  const issue = [
    "EXPIRED",
    "CANCELLED",
    "CLOSED",
    "SUSPENDED",
    "HIGH",
  ].includes(value);
  const pending = ["OPEN", "PENDING", "REVIEW"].includes(value);
  return (
    <span
      className={"badge" + (issue ? " failure" : pending ? " waiting" : "")}
    >
      <Icon name={issue ? "alert" : pending ? "clock" : "check"} />
      {children}
    </span>
  );
}

export function Priority({ value }: { value: "HIGH" | "NORMAL" }) {
  const { t } = useI18n();
  return value === "HIGH" ? (
    <State value={value}>{t.high}</State>
  ) : (
    <span>{t.normal}</span>
  );
}
