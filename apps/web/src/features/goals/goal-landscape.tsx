export function GoalLandscape() {
  return (
    <svg className="goal-landscape" aria-hidden="true" viewBox="0 0 280 132">
      <circle cx="88" cy="58" r="30" className="goal-landscape__sun" />
      <path
        className="goal-landscape__sky"
        d="M14 104Q54 48 94 76T165 76Q209 28 266 104Z"
      />
      <path
        className="goal-landscape__flag"
        d="M167 60V12Q178 5 188 12T210 12V35Q200 42 188 35T167 35"
      />
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="3"
        strokeLinecap="round"
        d="M167 8V60M42 34q6-3 11 3 3-7 10-7m48-8q5-2 9 3 3-6 9-6"
      />
      <path
        className="goal-landscape__hill"
        d="M50 104C112 103 126 49 167 49S214 94 266 104Q158 143 50 104Z"
      />
      <path
        fill="currentColor"
        d="M14 104Q45 74 92 88T175 93Q223 78 266 104Q140 152 14 104Z"
      />
      <path
        className="goal-landscape__trail"
        d="M112 122Q88 110 151 94C196 82 108 85 165 53C124 84 214 82 160 101Q132 111 146 125Z"
      />
    </svg>
  );
}
