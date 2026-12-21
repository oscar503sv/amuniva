import type { Goal } from "../../lib/queries/goals";

export function featuredGoal(goals: Goal[], today: string): Goal | undefined {
  const active = goals.filter(({ status }) => status === "ACTIVE");
  const pinned = active.find(({ featured }) => featured);
  if (pinned) return pinned;

  const dated = active
    .flatMap((goal) =>
      !goal.achieved && goal.targetDate
        ? [{ goal, date: goal.targetDate }]
        : [],
    )
    .sort((a, b) => a.date.localeCompare(b.date));
  return (
    dated.find(({ date }) => date >= today)?.goal ??
    dated.at(-1)?.goal ??
    active.sort((a, b) => Date.parse(b.createdAt) - Date.parse(a.createdAt))[0]
  );
}
