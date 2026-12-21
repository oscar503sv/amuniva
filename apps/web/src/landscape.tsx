// The winding path echoes the brand tagline. All fills use the Soft Organic palette.
export function Landscape() {
  return (
    <svg
      className="landscape"
      viewBox="0 0 600 340"
      width="600"
      height="340"
      aria-hidden="true"
    >
      <g fill="var(--color-peach)">
        <circle cx="420" cy="114" r="112" opacity=".09" />
        <circle cx="420" cy="114" r="96" opacity=".16" />
        <circle cx="420" cy="114" r="80" />
      </g>
      <g
        fill="none"
        stroke="var(--color-ivory)"
        strokeLinecap="round"
        strokeWidth="3"
      >
        <path d="M190 64q14-6 24 6 9-15 25-13M247 36q9-3 15 5 5-10 16-9M277 82q9-3 15 4 6-10 16-10" />
      </g>
      <path
        fill="var(--color-sage)"
        opacity=".45"
        d="M0 126Q63 82 152 123T304 112Q372 70 425 108T600 73V210H0Z"
      />
      <path
        fill="var(--color-sage)"
        d="M0 182Q69 99 136 129T259 142Q331 89 414 130T600 101V340H0Z"
      />
      <path
        fill="var(--color-green)"
        d="M0 159C170 147 201 237 349 183S515 119 600 160V340H0Z"
      />
      <path fill="var(--color-ink)" d="M0 219Q119 170 243 230T600 217V340H0Z" />
      <g fill="none" stroke="var(--color-sage)" opacity=".32" strokeWidth="2">
        <path d="M0 238q92-33 205 6M0 254q68-26 141-12M0 273q36-13 83-15M600 254q-30 2-54 14M600 272q-66 1-139 68M600 292q-48 2-100 48" />
      </g>
      <path
        fill="var(--color-ivory)"
        d="M366 177C294 195 266 216 359 222C531 234 454 281 304 340H109C246 275 571 248 334 231C238 224 269 196 366 177Z"
      />
      <g fill="var(--color-ink)">
        <path d="M92 213Q64 175 99 63Q130 178 106 213ZM133 212Q119 188 142 122Q162 181 146 212ZM518 260Q483 210 524 101Q555 213 532 260ZM467 261Q447 228 472 176Q495 237 480 261Z" />
      </g>
      <g
        fill="none"
        stroke="var(--color-sage)"
        strokeLinecap="round"
        strokeWidth="2"
      >
        <path d="M99 219V116m0 62-12-19m12 40 10-22M142 213v-54M524 251V151m0 56-13-24m13 56 12-24M473 268v-55" />
      </g>
    </svg>
  );
}
