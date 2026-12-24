// Decorative line icons. The containing control or adjacent text supplies the name.
const paths = {
  globe:
    "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM2 12h20M12 2c-5 5-5 15 0 20 5-5 5-15 0-20Z",
  menu: "M4 6h16M4 12h16M4 18h16",
  more: "M5 12h.01M12 12h.01M19 12h.01",
  close: "m6 6 12 12M18 6 6 18",
  home: "M3 10 12 3l9 7v10a1 1 0 0 1-1 1h-5v-7H9v7H4a1 1 0 0 1-1-1z",
  household:
    "M12.5 8a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0ZM2 21a7 6 0 0 1 14 0M15 4.5a3.5 3.5 0 0 1 0 7M17.5 15a6 6 0 0 1 4.5 6",
  bank: "M2 9h20L12 3 2 9ZM5 12v6m5-6v6m4-6v6m5-6v6M2 21h20",
  wallet:
    "M20 9V7H5a2 2 0 0 1-.5-4H17v4M3 5v13a2 2 0 0 0 2 2h15v-5m1-5h-5a2.5 2.5 0 0 0 0 5h5zM16 12.5h.1",
  card: "M5 5h14q2 0 2 2v10q0 2-2 2H5q-2 0-2-2V7q0-2 2-2ZM3 10h18M7 15h3",
  activity: "M3 6h2m4 0h12M3 12h2m4 0h12M3 18h2m4 0h12",
  budget: "M10 3a9 9 0 1 0 11 11H10zM14 2v8h8a9 9 0 0 0-8-8Z",
  plus: "M5 12h14M12 5v14",
  userPlus:
    "M12.5 7.5a3.5 3.5 0 1 1-7 0 3.5 3.5 0 1 1 7 0ZM2 20a7 6 0 0 1 14 0M16 10h6m-3-3v6",
  profile: "M16 8a4 4 0 1 1-8 0 4 4 0 1 1 8 0ZM4 21a8 7 0 0 1 16 0",
  logout: "M10 4H5q-2 0-2 2v12q0 2 2 2h5M9 12h12m-5-5 5 5-5 5",
  next: "m9 5 7 7-7 7",
  previous: "m15 5-7 7 7 7",
  chevronDown: "m5 9 7 7 7-7",
  calendar:
    "M5 5h14q2 0 2 2v12q0 2-2 2H5q-2 0-2-2V7q0-2 2-2ZM7 3v4m10-4v4M3 10h18",
  payments:
    "M5 5h14q2 0 2 2v12q0 2-2 2H5q-2 0-2-2V7q0-2 2-2ZM7 3v4m10-4v4M3 10h18m-6 6h4m-2-2v4",
  clock: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM12 7v5l3 2",
  pause: "M9 5v14m6-14v14",
  resume: "m8 5 11 7-11 7z",
  trash: "M3 6h18M9 6V3h6v3M5 6l1 15h12l1-15M10 10v7m4-7v7",
  archive: "M4 5h16v4H4zM6 9v10h12V9M10 13h4",
  link: "M10 14a4 4 0 0 0 5.66 0l3-3a4 4 0 0 0-5.66-5.66l-1 1M14 10a4 4 0 0 0-5.66 0l-3 3a4 4 0 0 0 5.66 5.66l1-1",
  unlink:
    "m13 11 4-4a4 4 0 0 0-5.66-5.66l-2 2M11 13l-4 4a4 4 0 0 0 5.66 5.66l2-2M8 3v3m-3-3 1.5 2M20 15v3m-3-1.5 2 1.5",
  edit: "M4 20h4L20 8l-4-4L4 16v4ZM14 6l4 4",
  skip: "M5 5l9 7-9 7zM19 5v14",
  search: "M10.5 4a6.5 6.5 0 1 1 0 13 6.5 6.5 0 0 1 0-13ZM15.5 15.5 21 21",
  arrow: "M4 12h16m-6-6 6 6-6 6",
  income: "M18 6 6 18m0-10v10h10",
  expense: "M6 18 18 6M8 6h10v10",
  transfer: "M3 8h18l-5-5M21 16H3l5 5",
  reverse: "M9 4 3 10l6 6M3 10h11a6 6 0 0 1 6 6v3",
  check: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM7 12l3 3 7-7",
  star: "M12 3l2.75 5.57 6.15.89-4.45 4.34 1.05 6.13L12 17.03 6.5 19.93l1.05-6.13L3.1 9.46l6.15-.89z",
  alert: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0ZM12 7v6m0 4v-.3",
  mail: "M5 5h14q2 0 2 2v10q0 2-2 2H5q-2 0-2-2V7q0-2 2-2ZM4 7l8 6 8-6",
  inbox: "M3 13h5l1.5 3h5l1.5-3h5M5.5 5h13L21 13v5q0 2-2 2H5q-2 0-2-2v-5z",
  bell: "M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9ZM10 21h4",
  lock: "M6 10h12q2 0 2 2v7q0 2-2 2H6q-2 0-2-2v-7q0-2 2-2ZM8 10V7a4 4 0 0 1 8 0v3m-4 4v3",
  eye: "M2 12Q12-2 22 12 12 26 2 12ZM15 12a3 3 0 1 1-6 0 3 3 0 1 1 6 0Z",
  eyeOff: "M3 3l18 18M10 5q7-1 12 7l-3 4M6 7l-4 5q6 9 14 6m-7-8a3 3 0 0 0 4 5",
} as const;

export type IconName = keyof typeof paths;

export function Icon({ name }: { name: IconName }) {
  return (
    <svg
      className="ui-icon"
      aria-hidden="true"
      viewBox="0 0 24 24"
      width="20"
      height="20"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.8"
      strokeLinecap="round"
      strokeLinejoin="round"
    >
      <path d={paths[name]} />
    </svg>
  );
}
