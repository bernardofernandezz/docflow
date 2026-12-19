// One outline icon set (24px grid, 1.5 stroke) so every glyph shares weight and style.
const paths = {
  home: 'M3.5 10.5 12 3.5l8.5 7V20a.5.5 0 0 1-.5.5h-5v-6h-6v6H4a.5.5 0 0 1-.5-.5z',
  grid: 'M4 4h6.5v6.5H4zM13.5 4H20v6.5h-6.5zM4 13.5h6.5V20H4zM16.75 13.5a3.25 3.25 0 1 1 0 6.5 3.25 3.25 0 0 1 0-6.5z',
  files: 'M8 3.5h7.5L20 8v10.5a1 1 0 0 1-1 1H8a1 1 0 0 1-1-1v-14a1 1 0 0 1 1-1zM15 3.5V8.5h5M4 7v13a1.5 1.5 0 0 0 1.5 1.5H16',
  queue: 'M12 3.5a8.5 8.5 0 1 1 0 17 8.5 8.5 0 0 1 0-17zM12 7.5V12l3 2',
  alert: 'M12 4 21 19.5H3zM12 10v4.5M12 17v.5',
  inbox: 'M3.5 13.5 6 5h12l2.5 8.5V19a1 1 0 0 1-1 1h-15a1 1 0 0 1-1-1zM3.5 13.5H8l1.5 2.5h5l1.5-2.5h4.5',
  upload: 'M12 15.5V4M7.5 8.5 12 4l4.5 4.5M4 15v4a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-4',
  audit: 'M12 3.5 19.5 6v5.5c0 4.5-3.2 7.8-7.5 9-4.3-1.2-7.5-4.5-7.5-9V6zM8.75 12l2.25 2.25 4.25-4.5',
  download: 'M12 4v11.5M7.5 11 12 15.5 16.5 11M4 15v4a1 1 0 0 0 1 1h14a1 1 0 0 0 1-1v-4',
  search: 'M11 4a7 7 0 1 1 0 14 7 7 0 0 1 0-14zM16 16l4 4',
  chevronLeft: 'M14.5 6 8.5 12l6 6',
  chevronRight: 'M9.5 6l6 6-6 6',
  arrowUpRight: 'M7.5 16.5 16.5 7.5M9 7.5h7.5V15',
  trendUp: 'M3.5 16.5 9 11l3.5 3.5 7-7M14.5 7.5h5v5',
  trendDown: 'M3.5 7.5 9 13l3.5-3.5 7 7M14.5 16.5h5v-5',
  sort: 'M8.5 9.5 12 6l3.5 3.5M8.5 14.5 12 18l3.5-3.5',
  close: 'M6 6l12 12M18 6 6 18',
  menu: 'M4 7h16M4 12h16M4 17h16',
  clock: 'M12 3.5a8.5 8.5 0 1 1 0 17 8.5 8.5 0 0 1 0-17zM12 7.5V12h4',
  refresh: 'M19.5 12a7.5 7.5 0 0 1-13 5.1M4.5 12a7.5 7.5 0 0 1 13-5.1M17.5 3.5v3.4h-3.4M6.5 20.5v-3.4h3.4',
  pause: 'M8.5 5.5v13M15.5 5.5v13',
  play: 'M7.5 5 18.5 12l-11 7z',
  trash: 'M4.5 7h15M9.5 7V4.5h5V7M6.5 7l1 12.5a1 1 0 0 0 1 .9h7a1 1 0 0 0 1-.9l1-12.5',
  plus: 'M12 5v14M5 12h14',
  users: 'M9 4.5a3.5 3.5 0 1 1 0 7 3.5 3.5 0 0 1 0-7zM2.5 19.5c.6-3.4 3.2-5.5 6.5-5.5s5.9 2.1 6.5 5.5M15.5 4.8a3.5 3.5 0 0 1 0 6.4M18 14.4c1.9.8 3.1 2.6 3.5 5.1',
  logout: 'M14.5 4.5H18a1.5 1.5 0 0 1 1.5 1.5v12a1.5 1.5 0 0 1-1.5 1.5h-3.5M10 8l-4 4 4 4M6 12h9.5',
  key: 'M8 10.5a4 4 0 1 1 0 8 4 4 0 0 1 0-8zM10.8 11.7 18.5 4M15.5 7l2.5 2.5M17.5 5l2 2',
  eye: 'M2.5 12S6 5.5 12 5.5 21.5 12 21.5 12 18 18.5 12 18.5 2.5 12 2.5 12zM12 9a3 3 0 1 1 0 6 3 3 0 0 1 0-6z',
  eyeOff: 'M4 4l16 16M9.9 5.8A9.6 9.6 0 0 1 12 5.5c6 0 9.5 6.5 9.5 6.5a17 17 0 0 1-2.6 3.4M6.4 7.4C3.9 9.1 2.5 12 2.5 12S6 18.5 12 18.5c1.6 0 3-.4 4.2-1M10 10a3 3 0 0 0 4 4',
  more: 'M12 6.5v.5M12 12v.5M12 17.5v.5',
  // Document types
  nota_fiscal: 'M6.5 3.5h11a1 1 0 0 1 1 1v16l-2.5-1.5-2.5 1.5-2.5-1.5-2.5 1.5-2.5-1.5-.5.3V4.5a1 1 0 0 1 1-1zM9 8h6M9 11.5h6M9 15h3.5',
  boleto: 'M3.5 6.5v11M6.5 6.5v11M9 6.5v11M12.5 6.5v11M15 6.5v11M18 6.5v11M20.5 6.5v11',
  contrato: 'M7 3.5h7.5L19 8v12a.5.5 0 0 1-.5.5h-11.5a.5.5 0 0 1-.5-.5V4a.5.5 0 0 1 .5-.5zM14.5 3.5V8H19M9 17c1.2-2.5 2.2-2.5 3 0s1.8 1.5 3-.5',
  recibo: 'M5.5 3.5h13v17l-2.2-1.4-2.1 1.4-2.2-1.4-2.2 1.4-2.1-1.4-2.2 1.4zM12 7.5v8M14 9.2c-.4-.7-1.1-1-2-1-1.2 0-2 .6-2 1.5 0 2.2 4 1.1 4 3.3 0 .9-.8 1.5-2 1.5-1 0-1.7-.4-2.1-1',
  extrato_bancario: 'M3.5 9.5 12 4l8.5 5.5M5.5 10v7M9.8 10v7M14.2 10v7M18.5 10v7M3.5 20h17',
  holerite: 'M3.5 6.5h17v11h-17zM12 9.5a2.5 2.5 0 1 1 0 5 2.5 2.5 0 0 1 0-5zM6.5 12h.5M17 12h.5',
  comprovante_pagamento: 'M12 3.5a8.5 8.5 0 1 1 0 17 8.5 8.5 0 0 1 0-17zM8.25 12.25l2.5 2.5 5-5',
  guia_imposto: 'M4 20.5h16M5.5 17.5h13M7 17.5V10M12 17.5V10M17 17.5V10M3.5 8.5 12 3.5l8.5 5z',
  outros: 'M7 3.5h7.5L19 8v12a.5.5 0 0 1-.5.5h-11.5a.5.5 0 0 1-.5-.5V4a.5.5 0 0 1 .5-.5zM14.5 3.5V8H19',
} as const

export type IconName = keyof typeof paths

export function Icon({ name, size = 20, className }: { name: IconName | string; size?: number; className?: string }) {
  const d = paths[name as IconName] ?? paths.outros
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth={1.5}
      strokeLinecap="round"
      strokeLinejoin="round"
      className={className}
      aria-hidden
    >
      <path d={d} />
    </svg>
  )
}
