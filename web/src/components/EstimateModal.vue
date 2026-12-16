<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { costCaption, costCoverage, formatCount } from '../format'
import type { ModelView, SliceView } from '../types'

const props = defineProps<{
  all?: SliceView
  models: ModelView[]
  vendors: SliceView[]
  total: string
}>()
const emit = defineEmits<{ close: [] }>()

type Row = {
  key: string
  model: string
  totalM: string
  prices: string
  cost: string
  priced: boolean
  coverage: string
}
type Group = { vendor: string; label: string; rows: Row[] }

// Listed card rates only; an unlisted component is omitted, never shown as
// $0.00 (a listed 0, e.g. free cache-write storage, does print).
function rate(n: number): string {
  return n.toLocaleString('en-US', { minimumFractionDigits: 2, maximumFractionDigits: 6 })
}

function unitPrices(m: ModelView): string {
  if (m.mixed_rates) return '多档计价'
  const parts: string[] = []
  const up = m.unit_prices
  if (up) {
    if (up.miss != null) parts.push(`in $${rate(up.miss)}`)
    if (up.cache_read != null) parts.push(`缓存读 $${rate(up.cache_read)}`)
    if (up.cache_create != null) parts.push(`缓存写 $${rate(up.cache_create)}`)
    if (up.output != null) parts.push(`出 $${rate(up.output)}`)
  }
  return parts.join(' · ')
}

const groups = computed<Group[]>(() => {
  const labels = new Map(props.vendors.map((v) => [v.id, v.label]))
  const out: Group[] = []
  const byVendor = new Map<string, Group>()
  for (const m of props.models) {
    let g = byVendor.get(m.vendor)
    if (!g) {
      g = { vendor: m.vendor, label: labels.get(m.vendor) || m.vendor || '(未知厂家)', rows: [] }
      byVendor.set(m.vendor, g)
      out.push(g)
    }
    const cost = costCaption(m) || '—'
    g.rows.push({
      key: `${m.vendor}/${m.id || m.label}`,
      model: m.label || m.id || '(未知模型)',
      totalM: m.total_m,
      prices: unitPrices(m) || '—',
      cost: m.standard_fallback_tokens ? cost + ' · 含基础档估算' : cost,
      priced: m.cost_status === 'complete',
      coverage: costCoverage(m),
    })
  }
  return out
})

const vendorCoverage = computed(() => new Map(props.vendors.map(v => [v.id, costCoverage(v)])))

const hasUnpriced = computed(() => groups.value.some((g) => g.rows.some((r) => !r.priced)))

const veil = ref<HTMLElement>()
onMounted(() => {
  veil.value?.querySelector<HTMLElement>('.est-close')?.focus()
})

function close() {
  emit('close')
}

function onKeydown(e: KeyboardEvent) {
  if (e.key === 'Escape') {
    e.stopPropagation()
    close()
    return
  }
  if (e.key !== 'Tab' || !veil.value) return
  const items = Array.from(
    veil.value.querySelectorAll<HTMLElement>('button, [href], [tabindex]:not([tabindex="-1"])'),
  ).filter((el) => !el.hasAttribute('disabled'))
  if (!items.length) return
  const first = items[0]
  const last = items[items.length - 1]
  const active = document.activeElement
  if (e.shiftKey && (active === first || !veil.value.contains(active))) {
    e.preventDefault()
    last.focus()
  } else if (!e.shiftKey && (active === last || !veil.value.contains(active))) {
    e.preventDefault()
    first.focus()
  }
}
</script>

<template>
  <div ref="veil" class="est-veil" @click.self="close" @keydown="onKeydown">
    <div class="est-modal" role="dialog" aria-modal="true" aria-label="估价明细">
      <div class="est-head">
        <h2>估价明细</h2>
        <button type="button" class="est-close" aria-label="关闭估价明细" @click="close">×</button>
      </div>
      <p class="est-note">API 或产品公开标价估算，非实际账单 · 单价 USD / 1M tokens</p>
      <div class="est-body">
        <section v-for="g in groups" :key="g.vendor" class="est-group">
          <h3>{{ g.label }} <small v-if="vendorCoverage.has(g.vendor)"> · 估价覆盖率 {{ vendorCoverage.get(g.vendor) }}</small></h3>
          <table>
            <thead>
              <tr>
                <th class="name">模型</th>
                <th class="num">用量</th>
                <th class="name">单价 /1M</th>
                <th class="num">覆盖率</th>
                <th class="num">估价</th>
              </tr>
            </thead>
            <tbody>
              <tr v-for="row in g.rows" :key="row.key">
                <td class="name">{{ row.model }}</td>
                <td class="num">{{ row.totalM }}</td>
                <td class="name est-prices">{{ row.prices }}</td>
                <td class="num">{{ row.coverage }}</td>
                <td class="num">{{ row.cost }}</td>
              </tr>
            </tbody>
          </table>
        </section>
      </div>
      <div class="est-total">
        <span>合计</span>
        <span v-if="all && all.total > 0">估价覆盖率 {{ costCoverage(all) }}
          <template v-if="all.unpriced_tokens"> · 未计价 {{ formatCount(all.unpriced_tokens) }} tokens</template>
        </span>
        <strong>{{ total }}</strong>
      </div>
      <p v-if="all?.standard_fallback_tokens" class="est-note">其中 {{ formatCount(all.standard_fallback_tokens) }} tokens 缺少逐次明细，按对应模型基础档估算。</p>
      <p v-if="all?.long_tier_tokens" class="est-note">已确认长档 {{ formatCount(all.long_tier_tokens) }} tokens，含该次输出。</p>
      <p v-if="hasUnpriced" class="est-note">未匹配型号或缺单价的用量未计入合计。</p>
    </div>
  </div>
</template>
