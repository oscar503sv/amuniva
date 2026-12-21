export function MemberMark({ name }: { name: string }) {
  const initial = Array.from(name.trim())[0]?.toUpperCase();
  const tone = ["sage", "clay", "sand"][(initial?.codePointAt(0) ?? 0) % 3];
  return (
    <span className="member-mark" data-skin={tone} aria-hidden="true">
      {initial}
    </span>
  );
}
