import type { AxisSel, CalendarSeries, Day, DrillTables, PeriodId, SummaryPayload } from './types'

export type CellKind = 'empty' | 'lit' | 'future' | 'unknown' | 'excluded'

export type Cell = {
  date: string
  kind: CellKind
  level: number
  day?: Day
  weekday: number
  weekIndex: number
}

function parseISODate(iso: string): Date {
  const [y, m, d] = iso.split('-').map(Number)
  return new Date(y, m - 1, d)
}

function formatISODate(d: Date): string {
  const y = d.getFullYear()
  const m = String(d.getMonth() + 1).padStart(2, '0')
  const day = String(d.getDate()).padStart(2, '0')
  return `${y}-${m}-${day}`
}

export function todayISO(): string {
  return formatISODate(new Date())
}

function mondayIndex(d: Date): number {
  return (d.getDay() + 6) % 7
}

export function layoutCells(opts: {
  windowFrom: string
  windowTo: string
  today: string
  days: Day[]
  period?: PeriodId
  incomplete?: boolean
}): Cell[] {
  const from = parseISODate(opts.windowFrom)
  const today = parseISODate(opts.today)
  const to = parseISODate(opts.windowTo)
  to.setDate(to.getDate() + 6 - mondayIndex(to))
  const start = new Date(today)
  const span = { today: 1, '7d': 7, '30d': 30, all: 0 }[opts.period ?? 'all']
  start.setDate(start.getDate() - span + 1)
  const byDate = new Map((opts.days ?? []).map((d) => [d.date, d]))
  const cells: Cell[] = []
  for (let cursor = new Date(from), i = 0; cursor.getTime() <= to.getTime(); cursor.setDate(cursor.getDate() + 1), i++) {
    const date = formatISODate(cursor)
    const hit = byDate.get(date)
    let kind: CellKind = 'empty'
    if (cursor.getTime() > today.getTime()) {
      kind = 'future'
    } else if (span && cursor < start) {
      kind = 'excluded'
    } else if (hit && hit.total > 0) {
      kind = 'lit'
    } else if (opts.incomplete) {
      kind = 'unknown'
    }
    cells.push({
      date,
      kind,
      level: hit?.level ?? 0,
      day: hit,
      weekday: mondayIndex(cursor),
      weekIndex: Math.floor(i / 7),
    })
  }
  return cells
}

export function brickCaption(cell: Cell): { date: string; amount: string } {
  const parts = cell.date.split('-')
  const date = `${Number(parts[1])}月${Number(parts[2])}日`
  if (cell.kind === 'future') return { date, amount: '未到' }
  if (cell.kind === 'excluded') return { date, amount: '周期外' }
  if (cell.kind === 'unknown') return { date, amount: '不可用' }
  if (cell.kind === 'empty' || !cell.day) return { date, amount: '0.00 M' }
  return { date, amount: cell.day.total_m }
}

export function brickAriaLabel(cell: Cell): string {
  const cap = brickCaption(cell)
  return `${cap.date} ${cap.amount}`
}

export function kilnStep(i: number, key: string, n: number): number {
  if (n <= 0 || i < 0 || i >= n) return i
  const weekday = i % 7
  switch (key) {
    case 'ArrowDown':
      return weekday < 6 && i + 1 < n ? i + 1 : i
    case 'ArrowUp':
      return weekday > 0 ? i - 1 : i
    case 'ArrowRight':
      return i + 7 < n ? i + 7 : i
    case 'ArrowLeft':
      return i - 7 >= 0 ? i - 7 : i
    case 'Home':
      return i - weekday
    case 'End': {
      const end = i - weekday + 6
      return end < n ? end : n - 1
    }
    default:
      return i
  }
}

const emptySeries: CalendarSeries = {
  days: [],
  stats: {
    peak_date: '',
    peak_total: 0,
    peak_total_m: '',
    today_total: 0,
    today_total_m: '',
    current_streak: 0,
    longest_streak: 0,
  },
}

export function selectSeries(payload: SummaryPayload | null | undefined, axis: AxisSel): CalendarSeries {
  const cal = payload?.calendar
  if (!cal) return emptySeries
  if (axis.kind === 'source') return cal.by_source?.[axis.id] ?? emptySeries
  if (axis.kind === 'vendor') return cal.by_vendor?.[axis.id] ?? emptySeries
  return cal.all ?? emptySeries
}

function defaultWindow(today: string): { from: string; to: string } {
  const d = parseISODate(today)
  const weekStart = new Date(d)
  weekStart.setDate(weekStart.getDate() - mondayIndex(d))
  const from = new Date(weekStart)
  from.setDate(from.getDate() - 52 * 7)
  return { from: formatISODate(from), to: today }
}

export function wallCells(payload: SummaryPayload | null | undefined, axis: AxisSel, today: string, period: PeriodId = 'all'): Cell[] {
  const cal = payload?.calendar
  const series = selectSeries(payload, axis)
  // Anchor the grid in the snapshot timezone, including on static demos.
  const cutoff = cal?.window_to || today
  const fallback = defaultWindow(cutoff)
  const slice = axis.kind === 'all' ? payload?.all :
    (axis.kind === 'source' ? payload?.by_source : payload?.by_vendor)?.find(row => row.id === axis.id)
  const incomplete = series === emptySeries || !cal?.window_to || !cal.window_from ||
    !slice?.quality || slice.quality === 'degraded' || slice.quality === 'absent'
  return layoutCells({
    windowFrom: cal?.window_from || fallback.from,
    windowTo: cal?.window_to || fallback.to,
    today: cutoff,
    period,
    incomplete,
    days: series.days ?? [],
  })
}

const emptyDrill: DrillTables = { models: [], workspaces: [], sessions: [] }

export function selectDrill(payload: SummaryPayload | null | undefined, axis: AxisSel): DrillTables {
  const drill = payload?.drill
  if (!drill) return emptyDrill
  if (axis.kind === 'source') return drill.by_source?.[axis.id] ?? emptyDrill
  if (axis.kind === 'vendor') return drill.by_vendor?.[axis.id] ?? emptyDrill
  return drill.all ?? emptyDrill
}
