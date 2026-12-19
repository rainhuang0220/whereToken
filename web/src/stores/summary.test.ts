import { createPinia, setActivePinia } from 'pinia'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchSummary, rescan } from '../api'
import type { SliceView, SummaryPayload } from '../types'
import { useSummaryStore } from './summary'

vi.mock('../api', () => ({
  fetchSummary: vi.fn(),
  rescan: vi.fn(),
}))

const fetchSummaryMock = vi.mocked(fetchSummary)
const rescanMock = vi.mocked(rescan)

function slice(total: number): SliceView {
  return {
    id: 'all',
    label: '合计',
    miss: 0,
    cache_read: 0,
    cache_create: 0,
    output: 0,
    total,
    miss_m: '0.00 M',
    cache_read_m: '0.00 M',
    cache_create_m: '0.00 M',
    output_m: '0.00 M',
    total_m: '0.00 M',
    hit_rate: null,
    hit_rate_text: '—',
    requests: 0,
    user_turns: 0,
    quality: 'authoritative',
  }
}

function payload(total: number): SummaryPayload {
  return {
    scanned_at: '2026-08-17T02:00:00+08:00',
    all: slice(total),
    by_source: [],
    by_vendor: [],
    by_source_vendor: [],
    errors: [],
  }
}

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (err: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

describe('summary store', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    vi.resetAllMocks()
  })

  it('setPeriod during the first hydrate still lands a payload', async () => {
    const first = deferred<SummaryPayload>()
    const windowed = deferred<SummaryPayload>()
    fetchSummaryMock.mockImplementation((since?: string) =>
      since === '7d' ? windowed.promise : first.promise,
    )
    const store = useSummaryStore()
    const hydrating = store.hydrate()
    const switching = store.setPeriod('7d')
    first.resolve(payload(1))
    windowed.resolve(payload(7))
    await Promise.all([hydrating, switching])
    expect(store.period).toBe('7d')
    expect(store.payload?.all.total).toBe(7)
    expect(rescanMock).not.toHaveBeenCalled()
  })

  it('keeps the old period label when the windowed fetch fails', async () => {
    const store = useSummaryStore()
    store.payload = payload(100)
    fetchSummaryMock.mockRejectedValue(new Error('summary 500'))
    await store.setPeriod('7d')
    expect(store.period).toBe('all')
    expect(store.payload?.all.total).toBe(100)
    expect(store.error).toBe('summary 500')
  })

  it('clears progress once a refresh settles', async () => {
    rescanMock.mockImplementation(async (onProgress) => {
      onProgress({ source: 'kimi', label: '正在读 Kimi Code…', index: 1, total: 1, status: 'reading' })
      return payload(42)
    })
    const store = useSummaryStore()
    await store.refresh()
    expect(store.loading).toBe(false)
    expect(store.progress).toBeNull()
    expect(store.payload?.all.total).toBe(42)
  })

  it('clears progress when a refresh fails', async () => {
    rescanMock.mockRejectedValue(new Error('scan 500'))
    const store = useSummaryStore()
    await store.refresh()
    expect(store.loading).toBe(false)
    expect(store.progress).toBeNull()
    expect(store.error).toBe('scan 500')
  })

  it('does not paint unauthorized or kick a rescan after session expiry', async () => {
    fetchSummaryMock.mockRejectedValue(new Error('unauthorized'))
    const store = useSummaryStore()
    await store.hydrate()
    expect(store.error).toBe('')
    expect(store.payload).toBeNull()
    expect(rescanMock).not.toHaveBeenCalled()
  })

  it('keeps all when the user returns to it before 7d resolves', async () => {
    const store = useSummaryStore()
    store.payload = payload(100)
    const pending = deferred<SummaryPayload>()
    fetchSummaryMock.mockReturnValueOnce(pending.promise)
    const switching = store.setPeriod('7d')
    await store.setPeriod('all')
    pending.resolve(payload(7))
    await switching
    expect(store.period).toBe('all')
    expect(store.payload?.all.total).toBe(100)
  })

  it('discards a quiet poll that arrived after a period switch', async () => {
    const store = useSummaryStore()
    store.payload = payload(100)
    const pending = deferred<SummaryPayload>()
    fetchSummaryMock.mockReturnValueOnce(pending.promise).mockResolvedValueOnce(payload(7))
    const poll = store.reloadQuiet()
    await store.setPeriod('7d')
    pending.resolve(payload(101))
    await poll
    expect(store.period).toBe('7d')
    expect(store.payload?.all.total).toBe(7)
  })

  it('keeps the displayed timestamp with its window if a refresh fails halfway', async () => {
    const store = useSummaryStore()
    store.period = '7d'
    store.payload = payload(7)
    store.scannedAt = 'previous'
    rescanMock.mockResolvedValueOnce(payload(120))
    fetchSummaryMock.mockRejectedValueOnce(new Error('summary 500'))
    await store.refresh()
    expect(store.payload?.all.total).toBe(7)
    expect(store.scannedAt).toBe('previous')
    expect(store.error).toBe('summary 500')
  })

  it('uses the returned window timestamp, not an earlier scan', async () => {
    const store = useSummaryStore()
    store.payload = payload(100)
    store.scannedAt = 'previous'
    fetchSummaryMock.mockResolvedValueOnce(payload(7))
    await store.setPeriod('7d')
    expect(store.scannedAt).toBe(new Date('2026-08-17T02:00:00+08:00').toLocaleString('zh-CN'))
  })

  it('keeps the requested period while the first scan is in progress', async () => {
    const store = useSummaryStore()
    const scan = deferred<SummaryPayload>()
    rescanMock.mockReturnValueOnce(scan.promise)
    let scanned = false
    fetchSummaryMock.mockImplementation(async () => scanned ? payload(7) : { ...payload(0), scanned_at: undefined })
    const refresh = store.refresh()
    const switching = store.setPeriod('7d')
    await switching
    scanned = true
    scan.resolve(payload(100))
    await refresh
    expect(store.period).toBe('7d')
    expect(store.payload?.all.total).toBe(7)
  })

  it('does not let a poll started during a switch replace the new data', async () => {
    const store = useSummaryStore()
    store.payload = payload(100)
    const pending = deferred<SummaryPayload>()
    fetchSummaryMock.mockResolvedValueOnce(payload(7)).mockReturnValueOnce(pending.promise)
    const switching = store.setPeriod('7d')
    const quiet = store.reloadQuiet()
    await switching
    pending.resolve(payload(101))
    await quiet
    expect(store.payload?.all.total).toBe(7)
  })

  it('replaces optional fields instead of mixing two periods', async () => {
    const store = useSummaryStore()
    store.payload = { ...payload(100), compare: { previous_total: 123, delta_pct: -12, by_source: [] } }
    fetchSummaryMock.mockResolvedValueOnce(payload(7))
    await store.setPeriod('7d')
    expect(store.payload?.compare).toBeUndefined()
  })

  it('honors another switch while the first scanned window is loading', async () => {
    const store = useSummaryStore()
    store.period = '7d'
    const pending = deferred<SummaryPayload>()
    const started = deferred<void>()
    rescanMock.mockResolvedValueOnce(payload(100))
    fetchSummaryMock.mockImplementationOnce(() => {
      started.resolve()
      return pending.promise
    })
    const refresh = store.refresh()
    await started.promise
    await store.setPeriod('all')
    pending.resolve(payload(7))
    await refresh
    expect(store.period).toBe('all')
    expect(store.payload?.all.total).toBe(100)
  })
})
