import { createSSRApp } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { renderToString } from '@vue/server-renderer'
import PublicAppearance from './themes/PublicAppearance.vue'
import { afterEach, describe, expect, it, vi } from 'vitest'
import { fetchSummary, rescan } from './api'

describe('demo mode', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
    vi.unstubAllGlobals()
  })

  it.each(['VITE_DEMO', 'VITE_HOSTED'])('%s limits the appearance panel to preview', async (env) => {
    vi.stubEnv(env, '1')
    const router = createRouter({ history: createMemoryHistory(), routes: [] })
    const app = createSSRApp(PublicAppearance).use(router)
    const html = await renderToString(app)
    expect(html).toContain('Appearance preview')
    expect(html).not.toContain('/api/public-profile')
    expect(html).not.toMatch(/<button(?![^>]*disabled)[^>]*>(Save on this computer|Publish to my GitHub profile)/)
  })

  it('fetchSummary reads the committed sample payload, not /api', async () => {
    vi.stubEnv('VITE_DEMO', '1')
    const seen: string[] = []
    vi.stubGlobal('fetch', async (url: RequestInfo | URL) => {
      seen.push(String(url))
      return new Response(
        JSON.stringify({ all: { total: 7 }, scanned_at: '2026-08-31T08:00:00+08:00' }),
        { status: 200 },
      )
    })
    const p = await fetchSummary('7d')
    expect(seen).toEqual([`${import.meta.env.BASE_URL}sample/7d.json`])
    expect(p.all.total).toBe(7)
  })

  it('rescan is inert and returns the all-period sample', async () => {
    vi.stubEnv('VITE_DEMO', '1')
    const seen: string[] = []
    vi.stubGlobal('fetch', async (url: RequestInfo | URL) => {
      seen.push(String(url))
      return new Response(JSON.stringify({ all: { total: 1 }, scanned_at: 'x' }), { status: 200 })
    })
    const p = await rescan(() => {})
    expect(seen).toEqual([`${import.meta.env.BASE_URL}sample/all.json`])
    expect(p.all.total).toBe(1)
  })

  it('fetchSummary without VITE_DEMO still hits /api', async () => {
    vi.stubEnv('VITE_DEMO', '')
    const seen: string[] = []
    vi.stubGlobal('fetch', async (url: RequestInfo | URL) => {
      seen.push(String(url))
      return new Response(JSON.stringify({ all: { total: 1 } }), { status: 200 })
    })
    await fetchSummary('today')
    expect(seen).toEqual(['/api/summary?since=today'])
  })

  it('hosted fetchSummary never reads sample JSON', async () => {
    vi.stubEnv('VITE_DEMO', '')
    vi.stubEnv('VITE_HOSTED', '1')
    const seen: string[] = []
    vi.stubGlobal('fetch', async (url: RequestInfo | URL) => {
      seen.push(String(url))
      return new Response(JSON.stringify({ all: { total: 1 }, hosted: { never_synced: true } }), {
        status: 200,
      })
    })
    await fetchSummary('today')
    expect(seen.some((u) => u.includes('sample/'))).toBe(false)
    expect(seen).toEqual(['/api/v1/dashboard/summary?since=today'])
  })
})

describe('local publication capabilities', () => {
  afterEach(() => {
    vi.unstubAllEnvs()
    vi.unstubAllGlobals()
  })
  it.each(['VITE_DEMO', 'VITE_HOSTED'])('%s cannot reach local reads or writes', async (mode) => {
    vi.stubEnv(mode, '1')
    const requested: string[] = []
    vi.stubGlobal('fetch', async (url: string) => {
      requested.push(url)
      return new Response('{}')
    })
    const { applyPublication, loadPublication, loadPreflight, postPublish, loadPublishJob } = await import('./themes/publicAppearance')
    const draft = { csrf: 'fixture', palette: 'cobalt', phase: 'awaiting_approval', phase_label: '', ready: true, preflight_id: 'fixture' }
    await Promise.allSettled([applyPublication('cobalt'), loadPublication(), loadPreflight('cobalt'), postPublish(draft, 'approve'), loadPublishJob()])
    expect(requested).toEqual([])
  })
})
