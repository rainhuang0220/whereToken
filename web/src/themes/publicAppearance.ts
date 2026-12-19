import { dashboardMode } from '../mode'
import { t, type Lang } from '../i18n'

export const PUBLIC_PALETTES = ['cobalt', 'magenta', 'newsprint'] as const

export type PublicPaletteId = (typeof PUBLIC_PALETTES)[number]

export type PublicationStatus =
  | 'unconfigured'
  | 'saved_locally'
  | 'pending'
  | 'ready_to_publish'
  | 'failed'
  | 'hosted'
  | 'loading'

export interface PublicationView {
  schema_version: number
  public_palette: PublicPaletteId
  revision: string
  updated_at?: string
  bundle_palette?: string
  bundle_revision?: string
  status: PublicationStatus
  preview_path?: string
  export_command: string
  error?: string
}

type Stop = [number, [number, number, number]]

const STOPS: Record<PublicPaletteId, Stop[]> = {
  cobalt: [
    [0, [0.88, 0.055, 260]],
    [0.25, [0.72, 0.14, 260]],
    [0.6, [0.54, 0.17, 260]],
    [1, [0.46, 0.18, 260]],
  ],
  magenta: [
    [0, [0.88, 0.08, 340]],
    [0.25, [0.72, 0.18, 340]],
    [0.6, [0.54, 0.18, 340]],
    [1, [0.46, 0.19, 340]],
  ],
  newsprint: [
    [0, [0.86, 0, 0]],
    [0.25, [0.67, 0, 0]],
    [0.6, [0.43, 0, 0]],
    [1, [0.2, 0, 0]],
  ],
}

export const PALETTE_LABEL: Record<PublicPaletteId, string> = {
  cobalt: 'Cobalt',
  magenta: 'Magenta',
  newsprint: 'Newsprint',
}

export function isPublicPalette(id: string | undefined | null): id is PublicPaletteId {
  return id === 'cobalt' || id === 'magenta' || id === 'newsprint'
}

export function coercePalette(id: string | undefined | null): PublicPaletteId {
  return isPublicPalette(id) ? id : 'newsprint'
}

/** Same order as the public page: share link, visitor choice, owner default, newsprint. */
export function resolveVisitorPalette(input: {
  url?: string | null
  visitor?: string | null
  published?: string | null
}): PublicPaletteId {
  if (isPublicPalette(input.url)) return input.url
  if (isPublicPalette(input.visitor)) return input.visitor
  if (isPublicPalette(input.published)) return input.published
  return 'newsprint'
}

export function emptyPublication(): PublicationView {
  return {
    schema_version: 1,
    public_palette: 'newsprint',
    revision: '0',
    status: 'loading',
    export_command: 'wheretoken profile build ./public-profile --public-palette newsprint',
  }
}

export function bundlePalette(view: PublicationView): PublicPaletteId | '' {
  return isPublicPalette(view.bundle_palette) ? view.bundle_palette : ''
}

export function publicationPending(selected: PublicPaletteId, view: PublicationView): boolean {
  if (view.status === 'loading' || view.status === 'hosted') return false
  if (view.status === 'saved_locally' || view.status === 'pending' || view.status === 'failed') return true
  const shipped = bundlePalette(view)
  if (!shipped) return selected !== view.public_palette
  return selected !== shipped
}

export function handoffFromQuery(query: Record<string, unknown> | undefined): { palette: PublicPaletteId | null; publish: boolean } {
  const raw = queryValue(query?.public_palette)
  const intent = queryValue(query?.intent)
  const palette = isPublicPalette(raw) ? raw : null
  return { palette, publish: intent === 'publish' && palette !== null }
}

function queryValue(value: unknown): string {
  if (typeof value === 'string') return value
  if (Array.isArray(value) && typeof value[0] === 'string') return value[0]
  return ''
}

export interface PublishEdit {
  slot: string
  before: string
  after: string
}

export interface PublishPreflight {
  preflight_id: string
  csrf: string
  phase: string
  phase_label: string
  ready: boolean
  idempotent?: boolean
  palette: string
  live_palette?: string
  local_palette?: string
  product_repo?: string
  product_branch?: string
  profile_repo?: string
  profile_branch?: string
  readme_path?: string
  pages_url?: string
  snapshot_id?: string
  asset_revision?: string
  cache_key?: string
  github_login?: string
  validation?: string
  provenance?: string
  static_svg?: boolean
  release_note?: string
  blockers?: string[]
  ahead?: string[]
  files?: { path: string; action: string }[]
  readme_edits?: PublishEdit[]
  presentation_before?: string
  presentation_after?: string
}

export interface PublishJob {
  phase: string
  phase_label: string
  palette?: string
  product_url?: string
  pages_run_url?: string
  profile_url?: string
  live_page?: string
  error?: string
  retry_readme?: boolean
  cache_key?: string
}

export function publishRunning(phase: string | undefined): boolean {
  return phase === 'updating_bundle' || phase === 'pushing_product' || phase === 'waiting_pages' || phase === 'live_verified' || phase === 'updating_readme'
}

function localRequest(url: string, options: RequestInit): Promise<Response> {
  if (dashboardMode() !== 'local') throw new Error('Local profile actions are unavailable')
  return fetch(url, options)
}

export async function loadPreflight(palette: PublicPaletteId): Promise<PublishPreflight> {
  const res = await localRequest('/api/public-profile/publish?palette=' + encodeURIComponent(palette), { cache: 'no-store' })
  if (!res.ok) throw new Error('could not prepare publish')
  return res.json() as Promise<PublishPreflight>
}

export async function postPublish(preflight: PublishPreflight, action: 'approve' | 'retry_readme'): Promise<PublishJob> {
  const res = await localRequest('/api/public-profile/publish', {
    method: 'POST',
    headers: {
      'Content-Type': 'application/json',
      'X-WhereToken-CSRF': preflight.csrf,
    },
    body: JSON.stringify({
      action,
      preflight_id: preflight.preflight_id,
      csrf: preflight.csrf,
      palette: preflight.palette,
    }),
  })
  if (!res.ok) throw new Error('publish was refused')
  return res.json() as Promise<PublishJob>
}

export async function loadPublishJob(): Promise<PublishJob | null> {
  const res = await localRequest('/api/public-profile/publish/job', { cache: 'no-store' })
  if (res.status === 404) return null
  if (!res.ok) throw new Error('could not read publish job')
  return res.json() as Promise<PublishJob>
}

export function handoffURL(palette: PublicPaletteId): string {
  return 'http://127.0.0.1:8787/themes?public_palette=' + encodeURIComponent(palette) + '&intent=publish#public-profile'
}

export function statusCopy(view: PublicationView, lang: Lang = 'en'): string {
  if (view.status === 'failed' && view.error) return view.error
  const key = view.status === 'loading' || view.status === 'hosted' || view.status === 'failed' || view.status === 'ready_to_publish' || view.status === 'saved_locally' || view.status === 'pending'
    ? 'status.' + view.status
    : 'status.unconfigured'
  return t(lang, key)
}

export function previewIntensity(index: number): number {
  const n = Math.imul(index + 1, 1103515245) + 12345
  const u = ((n >>> 0) % 1000) / 1000
  if (u < 0.46) return 0
  return (u - 0.46) / 0.54
}

export function previewIntensities(): number[] {
  return Array.from({ length: 371 }, (_, i) => previewIntensity(i))
}

export function heatHex(palette: PublicPaletteId, intensity: number): string {
  const stops = STOPS[palette]
  const t = Math.min(Math.max(intensity, 0), 1)
  let from = stops[0]
  let to = stops[stops.length - 1]
  for (let i = 1; i < stops.length; i++) {
    if (t <= stops[i][0]) {
      from = stops[i - 1]
      to = stops[i]
      break
    }
  }
  const span = to[0] - from[0] || 1
  const u = (t - from[0]) / span
  const color = from[1].map((value, i) => value + (to[1][i] - value) * u)
  return oklchHex(color[0], color[1], color[2])
}

function oklchHex(l: number, c: number, h: number): string {
  const radians = (h * Math.PI) / 180
  const a = c * Math.cos(radians)
  const b = c * Math.sin(radians)
  const lRoot = l + 0.3963377774 * a + 0.2158037573 * b
  const mRoot = l - 0.1055613458 * a - 0.0638541728 * b
  const sRoot = l - 0.0894841775 * a - 1.291485548 * b
  const ll = lRoot ** 3
  const mm = mRoot ** 3
  const ss = sRoot ** 3
  const rgb = [
    4.0767416621 * ll - 3.3077115913 * mm + 0.2309699292 * ss,
    -1.2684380046 * ll + 2.6097574011 * mm - 0.3413193965 * ss,
    -0.0041960863 * ll - 0.7034186147 * mm + 1.707614701 * ss,
  ]
  const channel = (linear: number) => {
    const encoded = linear <= 0.0031308 ? 12.92 * linear : 1.055 * linear ** (1 / 2.4) - 0.055
    return Math.round(Math.min(Math.max(encoded, 0), 1) * 255)
      .toString(16)
      .padStart(2, '0')
  }
  return '#' + rgb.map(channel).join('')
}

export async function loadPublication(): Promise<PublicationView> {
  if (dashboardMode() !== 'local') {
    return {
      ...emptyPublication(),
      status: 'hosted',
    }
  }
  const res = await localRequest('/api/public-profile', { cache: 'no-store' })
  if (!res.ok) throw new Error('could not read public profile appearance')
  return normalizePublication(await res.json())
}

export async function applyPublication(palette: PublicPaletteId): Promise<PublicationView> {
  const res = await localRequest('/api/public-profile', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ public_palette: palette }),
  })
  if (!res.ok) throw new Error('could not apply public profile appearance')
  return normalizePublication(await res.json())
}

function normalizePublication(raw: unknown): PublicationView {
  const body = raw && typeof raw === 'object' ? (raw as Partial<PublicationView>) : {}
  const status = body.status
  const known: PublicationStatus[] = [
    'unconfigured',
    'saved_locally',
    'pending',
    'ready_to_publish',
    'failed',
    'hosted',
    'loading',
  ]
  return {
    schema_version: 1,
    public_palette: coercePalette(body.public_palette),
    revision: typeof body.revision === 'string' ? body.revision : '0',
    updated_at: body.updated_at,
    bundle_palette: isPublicPalette(body.bundle_palette) ? body.bundle_palette : undefined,
    bundle_revision: body.bundle_revision,
    status: known.includes(status as PublicationStatus) ? (status as PublicationStatus) : 'failed',
    preview_path: typeof body.preview_path === 'string' ? body.preview_path : undefined,
    export_command:
      typeof body.export_command === 'string' && body.export_command
        ? body.export_command
        : emptyPublication().export_command,
    error: typeof body.error === 'string' ? body.error : undefined,
  }
}
