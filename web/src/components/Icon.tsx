const PATHS = {
  gauge: "M4 18a8 8 0 1 1 16 0M12 18l4-6",
  box: "M4 8l8-4 8 4v8l-8 4-8-4zM4 8l8 4 8-4M12 12v8",
  terminal: "M4 5h16v14H4zM8 10l3 2.5L8 15M13 15h3",
  package: "M12 4v10M8 10l4 4 4-4M5 16v4h14v-4",
  sword: "M19 4l-9 9M19 4v4l-7 7M19 4h-4l-7 7M7 12l5 5M9.500 14.500L5 19",
  users: "M9 11a3 3 0 1 0 0-6 3 3 0 0 0 0 6zM3 19c0-3 2.500-5 6-5s6 2 6 5M16 5.500a3 3 0 0 1 0 5M17.500 14.500c2 .6 3.500 2.200 3.500 4.500",
  key: "M8 16a4 4 0 1 1 3.500-6H20v4h-3v2h-3v-2h-2.500A4 4 0 0 1 8 16zM8 12h.01",
  scroll: "M6 4h12v16H6zM9 8h6M9 12h6M9 16h3",
  menu: "M4 7h16M4 12h16M4 17h16",
  close: "M6 6l12 12M18 6L6 18",
  check: "M5 12.500l4.500 4.500L19 7.500",
  alert: "M12 4l9 16H3zM12 10v4M12 17h.01",
  info: "M12 21a9 9 0 1 0 0-18 9 9 0 0 0 0 18zM12 11v5M12 8h.01",
  copy: "M9 9h10v11H9zM15 9V4H5v11h4",
  download: "M12 4v11M7.500 10.500L12 15l4.500-4.500M5 20h14",
  upload: "M12 16V5M7.500 9.500L12 5l4.500 4.500M5 20h14",
  refresh: "M19 8a8 8 0 1 0 1 6M20 4v4.500h-4.500",
  logout: "M10 5H5v14h5M14 8l4 4-4 4M18 12H9",
  pause: "M9 6v12M15 6v12",
  play: "M8 5.500v13l10-6.500z",
  plus: "M12 5v14M5 12h14",
  search: "M10.500 17a6.500 6.500 0 1 0 0-13 6.500 6.500 0 0 0 0 13zM15.500 15.500L20 20",
  mail: "M4 6h16v12H4zM4 7l8 6 8-6",
  inbox: "M4 13l3-8h10l3 8v6H4zM4 13h5l1 2h4l1-2h5",
  coins: "M12 9c3.900 0 7-1.100 7-2.500S15.900 4 12 4 5 5.100 5 6.500 8.100 9 12 9zM5 6.500v11C5 18.900 8.100 20 12 20s7-1.100 7-2.500v-11M5 12c0 1.400 3.100 2.500 7 2.500s7-1.100 7-2.500",
  calendar: "M4 6h16v14H4zM4 10.500h16M8 4v4M16 4v4",
  bag: "M5 9h14l1 11H4zM8.500 9V7.500a3.500 3.500 0 0 1 7 0V9",
  shield: "M12 4l7 3v5c0 4-3 7-7 8-4-1-7-4-7-8V7z",
  gift: "M5 11h14v9H5zM4 7h16v4H4zM12 7v13M12 7C8.500 7 7.500 5.800 7.500 4.800 7.500 2.500 11 2.800 12 7zM12 7c3.500 0 4.500-1.200 4.500-2.200C16.500 2.500 13 2.800 12 7z",
} as const;

export type IconName = keyof typeof PATHS;

export function Icon({ name, size = 18 }: { name: IconName; size?: number }) {
  return (
    <svg
      className="icon"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.75"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden="true"
    >
      <path d={PATHS[name]} />
    </svg>
  );
}

export function GateMark({ size = 28 }: { size?: number }) {
  return (
    <svg width={size} height={size} viewBox="0 0 32 32" fill="none" aria-hidden="true">
      <path d="M4 28V15C4 8.400 9.400 4 16 4s12 4.400 12 11v13h-6V16c0-3.500-2.500-6-6-6s-6 2.500-6 6v12z" fill="var(--gold)" />
      <path d="M16 15l3 5-3 8-3-8z" fill="var(--text)" />
    </svg>
  );
}
