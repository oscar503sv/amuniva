import { Icon } from "@amuniva/ui";
import { Link } from "@tanstack/react-router";
import { useI18n } from "./lib/i18n";
import type { ReactNode } from "react";

export function BackLink({ destination }: { destination: "/" }) {
  const { t } = useI18n();
  return (
    <Link className="back" to={destination}>
      <Icon name="previous" />
      {t.back}
    </Link>
  );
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
