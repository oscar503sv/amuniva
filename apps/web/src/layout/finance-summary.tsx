import type { ReactNode } from "react";
import { Icon, type IconName } from "@amuniva/ui";
import { useMoneyFormat } from "../lib/privacy";
import "./finance-summary.css";

export function SummaryDial({
  percent,
  children,
}: {
  percent: number;
  children: ReactNode;
}) {
  const { hidden } = useMoneyFormat();
  return (
    <div className="summary-dial" aria-hidden="true">
      <svg viewBox="0 0 120 120" fill="none" strokeWidth="10">
        <circle cx="60" cy="60" r="53" className="summary-dial__track" />
        {!hidden && percent > 0 && (
          <circle
            cx="60"
            cy="60"
            r="53"
            pathLength="100"
            strokeDasharray={`${percent} 100`}
            transform="rotate(-90 60 60)"
          />
        )}
      </svg>
      {hidden ? <Icon name="eyeOff" /> : children}
    </div>
  );
}

export function StatusLabel({
  icon,
  children,
}: {
  icon: IconName;
  children: ReactNode;
}) {
  return (
    <span className="summary-status">
      <Icon name={icon} />
      {children}
    </span>
  );
}
