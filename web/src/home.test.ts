import { readFileSync } from 'node:fs'
import { createSSRApp } from 'vue'
import { createMemoryHistory, createRouter } from 'vue-router'
import { renderToString } from '@vue/server-renderer'
import { createPinia } from 'pinia'
import { expect, it } from 'vitest'
import Home from './pages/Home.vue'
import { useSummaryStore } from './stores/summary'
import type { SummaryPayload } from './types'

function sample(): SummaryPayload {
  return JSON.parse(readFileSync(new URL('../public/sample/7d.json', import.meta.url), 'utf8'))
}

async function render(payload: SummaryPayload) {
  const pinia = createPinia()
  const router = createRouter({ history: createMemoryHistory(), routes: [{ path: '/themes', component: Home }] })
  const app = createSSRApp(Home).use(pinia).use(router)
  const store = useSummaryStore(pinia)
  store.payload = payload
  store.period = '7d'
  return renderToString(app)
}

it('labels the measured days, cutoff and timezone rather than counting a full wall', async () => {
  const payload = sample()
  payload.calendar!.timezone = 'Asia/Shanghai'
  const html = await render(payload)
  expect(html).toContain('2026-08-29')
  expect(html).toContain('2026-09-04')
  expect(html).toContain('Asia/Shanghai')
  expect(html).toContain('7 天有用量')
  expect(html).toContain('周期外')
  expect(html).not.toContain('过去 53 周有')
})

it('exposes missing coverage without inventing a zero streak', async () => {
  const payload = sample()
  delete payload.calendar
  const html = await render(payload)
  expect(html).toContain('日历数据不可用')
  expect(html).not.toContain('>0 天<')
  expect(html).not.toContain('>0<em>天')
})

it('explains gaps without losing measured days or claiming complete usage', async () => {
  const payload = sample()
  payload.all.quality = 'degraded'
  payload.calendar!.all.days.pop()
  payload.calendar!.all.stats.today_total = 0
  payload.calendar!.all.stats.today_total_m = '0.00 M'
  const html = await render(payload)
  expect(html).toContain('6 天有用量')
  expect(html).toContain('1 天数据不完整')
  expect(html).toContain('9月4日 不可用')
  expect(html).not.toMatch(/当日用量<\/span><strong>0\.00 M/)
})
