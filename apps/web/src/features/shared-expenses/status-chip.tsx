import { Icon } from "@amuniva/ui";
import type { IconName } from "@amuniva/ui";
import { useI18n } from "../../lib/i18n";
import type {
  AllocationStatus,
  SharedExpenseStatus,
} from "../../lib/queries/shared-expenses";
import {
  allocationLabel,
  allocationTone,
  statusLabel,
  statusTone,
} from "./expense-actions";

type Tone = "wait" | "ok" | "bad" | "muted";

// Status is carried by text and an icon, never by color alone.
const toneIcon: Record<Tone, IconName> = {
  wait: "clock",
  ok: "check",
  bad: "alert",
  muted: "archive",
};

function Chip({ tone, label }: { tone: Tone; label: string }) {
  return (
    <span className={`shared-chip shared-chip--${tone}`}>
      <Icon name={toneIcon[tone]} />
      {label}
    </span>
  );
}

export function ExpenseStatusChip({ status }: { status: SharedExpenseStatus }) {
  const { t } = useI18n();
  return <Chip tone={statusTone[status]} label={t[statusLabel[status]]} />;
}

export function AllocationStatusChip({ status }: { status: AllocationStatus }) {
  const { t } = useI18n();
  return (
    <Chip tone={allocationTone[status]} label={t[allocationLabel[status]]} />
  );
}
