export function PlusGarden() {
  return (
    <svg className="plus-garden" viewBox="0 0 340 220" aria-hidden="true">
      <g className="plus-sun">
        <circle
          cx="222"
          cy="116"
          r="98"
          fill="none"
          stroke="var(--color-sage)"
          opacity=".4"
        />
        <circle
          cx="222"
          cy="116"
          r="82"
          fill="none"
          stroke="var(--color-sage)"
          opacity=".6"
        />
        <circle cx="222" cy="116" r="67" fill="var(--skin-sand-bg)" />
      </g>
      <path fill="var(--color-sage)" d="M0 220Q67 124 151 150T340 93V220Z" />
      <path fill="var(--color-peach)" d="M166 173V119L202 86L239 119V173Z" />
      <path fill="var(--color-surface)" d="M239 119H284V173H239Z" />
      <path
        fill="var(--skin-terracotta-bg)"
        d="M155 121L201 79H252L295 121H236L201 91L166 121Z"
      />
      <path
        fill="var(--color-green)"
        d="M190 171V144a11 11 0 0 1 22 0V171ZM252 132h17v19h-17z"
      />
      <path fill="var(--skin-moss-bg)" d="M87 220Q159 130 340 170V220Z" />
      <path fill="var(--color-ink)" d="M0 220Q35 161 137 183T340 150V220Z" />
      <g fill="var(--color-sage)">
        <path d="M99 159Q44 162 33 105Q84 100 99 159ZM104 132Q69 91 105 48Q142 94 104 132ZM111 152Q123 103 167 106Q161 147 111 152Z" />
      </g>
      <g strokeWidth="3" strokeLinecap="round" fill="none">
        <path
          stroke="var(--color-ink)"
          d="M104 210V85M104 164L56 122M104 158L146 122"
        />
        <path
          stroke="var(--color-surface)"
          d="M137 47q11-3 17 6 3-10 15-12m9-11q7-2 12 4 2-7 10-8"
        />
        <path
          stroke="var(--color-peach)"
          d="M302 43v16m-8-8h16M62 63v10m-5-5h10"
        />
      </g>
      <path
        fill="var(--color-green)"
        d="M310 199Q277 136 310 71Q346 134 310 199Z"
      />
      <path
        d="M310 220V110m0 60-12-19m12-7 11-15"
        stroke="var(--color-sage)"
        strokeWidth="2"
        fill="none"
      />
    </svg>
  );
}
