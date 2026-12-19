<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref } from 'vue'
import AxisDamper from '../components/AxisDamper.vue'
import DrillPanel from '../components/DrillPanel.vue'
import FiringVeil from '../components/FiringVeil.vue'
import FoundryMarks from '../components/FoundryMarks.vue'
import KilnKid from '../components/KilnKid.vue'
import KilnWall from '../components/KilnWall.vue'
import KpiRow from '../components/KpiRow.vue'
import SliceTable from '../components/SliceTable.vue'
import { costCaption, derivationCaption, formatCount, qualityCaption, sourceVendorCell } from '../format'
import {
  collectKilnMouth,
  observatoryCursorWindowHint,
  observatoryDegradedLines,
  observatoryEmptyHint,
  observatoryHasDrill,
  observatoryHasSlice,
  observatoryInsightCaption,
  observatoryScanErrorHint,
} from '../observatory'
import { selectDrill, selectSeries, todayISO, wallCells } from '../grid'
import CopyCommand from '../components/CopyCommand.vue'
import HostedAccountMenu from '../components/HostedAccountMenu.vue'
import {
  connectTitle,
  loginOnce,
  neverSyncedBody,
  neverSyncedTitle,
  staleNote,
  waitingSyncBody,
  waitingSyncTitle,
} from '../hosted/copy'
import { hostedPhase } from '../hosted/state'
import { useSummaryStore } from '../stores/summary'
import type { AxisSel, CalendarSeries, DrillTables, PeriodId } from '../types'

const store = useSummaryStore()
const demo = import.meta.env.VITE_DEMO === '1'
const hosted = import.meta.env.VITE_HOSTED === '1'
const payload = computed(() => store.payload)
const phase = computed(() => (hosted ? hostedPhase(payload.value) : ''))
const showHostedWait = computed(
  () => hosted && (phase.value === 'logged_in_no_device' || phase.value === 'paired_no_sync'),
)
const periods: { id: PeriodId; label: string }[] = [
  { id: 'today', label: '今日' },
  { id: '7d', label: '7 天' },
  { id: '30d', label: '30 天' },
  { id: 'all', label: '全部' },
]
const compareText = computed(() => {
  const pct = payload.value?.compare?.delta_pct
  if (pct == null || store.period === 'all') return ''
  const sign = pct > 0 ? '+' : ''
  return `较上期 ${sign}${Math.round(pct)}%`
})
const compareSources = computed(() => payload.value?.compare?.by_source ?? [])
const claudeDegraded = computed(() =>
  payload.value?.by_source?.some((s) => s.id === 'claude' && s.quality === 'degraded'),
)
const cursorAbsent = computed(() =>
  payload.value?.by_source?.some((s) => s.id === 'cursor' && s.quality === 'absent'),
)
const cursorDegraded = computed(() =>
  payload.value?.by_source?.some((s) => s.id === 'cursor' && s.quality === 'degraded'),
)
const traeAbsent = computed(() =>
  payload.value?.by_source?.some((s) => s.id === 'trae' && s.quality === 'absent'),
)
const traeDegraded = computed(() =>
  payload.value?.by_source?.some((s) => s.id === 'trae' && s.quality === 'degraded'),
)
const loginHint = computed(() => {
  const errs = payload.value?.errors ?? []
  const expired = (id: string) =>
    errs.some(
      (e) =>
        e.startsWith(`${id}:`) && (e.includes('已失效') || e.includes('未找到本机登录态')),
    )
  const hasRowError = (id: string) =>
    payload.value?.by_source?.some((s) => s.id === id && Boolean(s.error))
  const names: string[] = []
  if (!traeAbsent.value && !hasRowError('trae') && (expired('trae') || traeDegraded.value)) {
    names.push('Trae')
  }
  if (!cursorAbsent.value && !hasRowError('cursor') && (expired('cursor') || cursorDegraded.value)) {
    names.push('Cursor')
  }
  if (!names.length) return ''
  return `${names.join(' / ')} 需要 IDE 已登录。登录后点「刷新」重新煅烧本机账本；浏览器重载只会显示上次结果。`
})
const degradedLines = computed(() =>
  payload.value ? observatoryDegradedLines(payload.value) : [],
)
const emptyHint = computed(() =>
  hosted || !payload.value ? '' : observatoryEmptyHint(payload.value),
)
const showSlices = computed(() => (payload.value ? observatoryHasSlice(payload.value) : false))
const showDrill = computed(() => observatoryHasDrill(drill.value))
const cursorWindowHint = computed(() =>
  payload.value ? observatoryCursorWindowHint(payload.value) : '',
)
const scanErrorHint = computed(() => observatoryScanErrorHint(store.error, Boolean(payload.value)))
const offlineBanner = computed(() =>
  payload.value?.offline ? 'offline · 只用本机账本，没有请求 Cursor/Trae 云端' : '',
)
const axis = ref<AxisSel>({ kind: 'all', id: 'all' })

const series = computed<CalendarSeries>(() => selectSeries(payload.value, axis.value))

const cells = computed(() => wallCells(payload.value, axis.value, todayISO(), store.period))
const drill = computed<DrillTables>(() => selectDrill(payload.value, axis.value))
const insightCaption = computed(() => observatoryInsightCaption(axis.value))

const calendar = computed(() => payload.value?.calendar)
const measured = computed(() => cells.value.filter(c => c.kind === 'lit' || c.kind === 'empty'))
const allStats = computed(() => {
  const all = payload.value?.all
  if (!all || !calendar.value?.window_to || !all.quality || all.quality === 'absent' ||
    (all.quality === 'degraded' && !all.total)) return
  return calendar.value.all?.stats
})
const todayAmount = computed(() => {
  if (payload.value?.all.quality === 'degraded' && !allStats.value?.today_total) return '不可用'
  return allStats.value?.today_total_m
})
const summaryText = computed(() => {
  const cal = calendar.value
  if (!cal?.window_from || !cal.window_to) return '日历数据不可用'
  const start = cells.value.find(c => c.kind !== 'excluded')?.date
  const dates = start === cal.window_to ? start : `${start} 至 ${cal.window_to}`
  const timezone = cal.timezone === 'Local' ? '扫描端本地时间' : cal.timezone
  const active = measured.value.filter(c => c.kind === 'lit').length
  const missing = cells.value.filter(c => c.kind === 'unknown').length
  return [
    `窑墙 ${dates}`, timezone,
    measured.value.length ? `${active} 天有用量` : '日历数据不可用',
    missing ? `${missing} 天数据不完整` : '',
    store.period === 'all' ? '总用量按全部历史统计' : '',
  ].filter(Boolean).join(' · ')
})

const mouthLines = computed(() =>
  collectKilnMouth({
    offlineBanner: offlineBanner.value,
    cursorWindowHint: cursorWindowHint.value,
    claudeDegraded: claudeDegraded.value,
    cursorAbsent: cursorAbsent.value,
    traeAbsent: traeAbsent.value,
    degradedLines: degradedLines.value,
    loginHint: loginHint.value,
  }),
)

const statusKind = computed(() => {
  if (hosted) {
    if (phase.value === 'logged_in_no_device') return '未连接设备'
    if (phase.value === 'paired_no_sync') return waitingSyncTitle
    if (phase.value === 'stale') return staleNote
    return '云端账本'
  }
  if (emptyHint.value) return '空窑'
  if (!payload.value) return '未煅烧'
  if (demo) return '演示数据'
  if (payload.value.offline) return 'offline'
  return '本机账本'
})

const hostedDevice = computed(() => payload.value?.hosted?.devices?.find((d) => !d.revoked))
const hostedSync = computed(() => payload.value?.hosted?.last_sync_at || hostedDevice.value?.last_sync)
const hostedSources = computed(() => payload.value?.by_source?.length ?? 0)
let pollTimer = 0

function scheduleHostedPoll() {
  window.clearTimeout(pollTimer)
  if (!hosted) return
  if (phase.value !== 'paired_no_sync' && phase.value !== 'logged_in_no_device') return
  pollTimer = window.setTimeout(async () => {
    await store.reloadQuiet()
    scheduleHostedPoll()
  }, document.hidden ? 8000 : 2500)
}

onMounted(() => {
  void store.hydrate().then(() => scheduleHostedPoll())
  document.addEventListener('visibilitychange', scheduleHostedPoll)
})
onUnmounted(() => {
  window.clearTimeout(pollTimer)
  document.removeEventListener('visibilitychange', scheduleHostedPoll)
})
</script>

<template>
  <div class="forge">
    <header class="rail">
      <div class="rail-brand">
        <KilnKid :pose="store.loading ? 'fire' : emptyHint ? 'blink' : 'grin'" size="sm" />
        <div class="rail-name">
          <h1>whereToken</h1>
          <p class="whisper">本机 token 窑</p>
        </div>
      </div>
      <div class="rail-meta">
        <p class="status-line">
          <span>{{ store.scannedAt || '尚未扫描' }}</span>
          <span class="status-dot" aria-hidden="true">·</span>
          <span>{{ statusKind }}</span>
          <template v-if="hosted && hostedDevice">
            <span class="status-dot" aria-hidden="true">·</span>
            <span>{{ hostedDevice.label }}</span>
            <span class="status-dot" aria-hidden="true">·</span>
            <span>{{
              hostedSync && !hostedSync.startsWith('0001') ? hostedSync : waitingSyncTitle
            }}</span>
            <span class="status-dot" aria-hidden="true">·</span>
            <span>{{ hostedSources }} 源</span>
          </template>
        </p>
        <div class="rail-actions">
          <router-link class="lever" to="/themes">主题</router-link>
          <button
            v-if="!demo"
            type="button"
            class="lever"
            :class="{ busy: store.loading }"
            :disabled="store.loading"
            :aria-busy="store.loading"
            @click="store.refresh()"
          >
            {{ hosted && store.loading ? '读取中…' : store.loading ? '煅烧中…' : '刷新' }}
          </button>
          <HostedAccountMenu v-if="hosted" />
        </div>
      </div>
    </header>

    <p v-if="phase === 'stale'" class="note">
      {{ staleNote }}
      <CopyCommand command="wheretoken sync" />
    </p>
    <p v-if="store.error" class="err">{{ store.error }}</p>
    <p v-if="scanErrorHint && !hosted" class="note">{{ scanErrorHint }}</p>
    <section v-if="phase === 'logged_in_no_device'" class="cold-kiln" aria-live="polite">
      <KilnKid pose="blink" size="md" />
      <div>
        <p class="cold-kicker">{{ connectTitle }}</p>
        <p class="cold-copy">{{ neverSyncedTitle }}</p>
        <p class="cold-copy">{{ neverSyncedBody }}</p>
        <p class="cold-copy">{{ loginOnce }}</p>
        <CopyCommand command="wheretoken login" />
      </div>
    </section>
    <section v-else-if="phase === 'paired_no_sync'" class="cold-kiln" aria-live="polite">
      <KilnKid pose="fire" size="md" />
      <div>
        <p class="cold-kicker">{{ waitingSyncTitle }}</p>
        <p class="cold-copy">{{ waitingSyncBody }}</p>
      </div>
    </section>

    <section v-if="emptyHint && !store.loading" class="cold-kiln" aria-live="polite">
      <KilnKid pose="blink" size="md" />
      <div>
        <p class="cold-kicker">窑里还是冷的</p>
        <p class="cold-copy">{{ emptyHint }}</p>
      </div>
    </section>

    <details v-if="mouthLines.length && !showHostedWait" class="kiln-mouth">
      <summary>窑口 · {{ mouthLines.length }}</summary>
      <p v-for="line in mouthLines" :key="line" class="note">{{ line }}</p>
    </details>

    <template v-if="!showHostedWait">
    <div class="period" role="group" aria-label="时间范围">
      <button
        v-for="p in periods"
        :key="p.id"
        type="button"
        class="lever"
        :class="{ primary: store.period === p.id }"
        :aria-pressed="store.period === p.id"
        @click="store.setPeriod(p.id)"
      >
        {{ p.label }}
      </button>
    </div>

    <AxisDamper
      v-if="payload"
      v-model="axis"
      :sources="payload.by_source"
      :vendors="payload.by_vendor"
    />

    <section class="hearth">
      <div class="hearth-stage">
        <KilnWall :cells="cells" :peak-date="series.stats.peak_date" />
        <FiringVeil v-if="store.loading" :progress="store.progress" />
      </div>
      <FoundryMarks :stats="measured.length ? series.stats : undefined" />
    </section>
    <p v-if="payload" class="note wall-scope" role="status">{{ summaryText }}</p>

    <template v-if="payload">
      <KpiRow
        :all="payload.all"
        :max-streak="allStats?.longest_streak"
        :current-streak="allStats?.current_streak"
        :compare-text="compareText"
        :today-total-m="todayAmount"
        :peak-total-m="allStats?.peak_total_m"
        :peak-date="allStats?.peak_date"
        :portrait="payload.portrait"
        :by-model="payload.by_model"
        :by-vendor="payload.by_vendor"
      />
      <p v-if="compareSources.length && store.period !== 'all'" class="period-delta">
        <span v-for="row in compareSources" :key="row.id">
          {{ row.label }} {{ row.delta_text }}
        </span>
      </p>

      <div v-if="showSlices" class="split">
        <SliceTable
          title="按工具"
          :rows="payload.by_source"
          :show-turns="true"
          :active-id="axis.kind === 'source' ? axis.id : ''"
          @select="axis = { kind: 'source', id: $event }"
        />
        <SliceTable
          title="按厂家"
          :rows="payload.by_vendor"
          :active-id="axis.kind === 'vendor' ? axis.id : ''"
          @select="axis = { kind: 'vendor', id: $event }"
        />
      </div>

      <DrillPanel v-if="showDrill" :pack="drill" />

      <details v-if="payload.insights?.length" class="why">
        <summary>用量说明</summary>
        <p v-if="insightCaption" class="note">{{ insightCaption }}</p>
        <p v-for="line in payload.insights" :key="line.kind + line.text" class="note">{{ line.text }}</p>
      </details>

      <details v-if="payload.why?.length" class="why">
        <summary>这个数字怎么来的</summary>
        <table>
          <thead>
            <tr>
              <th class="name">来源</th>
              <th class="num">记录</th>
              <th class="num">未命中</th>
              <th class="num">缓存读</th>
              <th class="num">缓存写</th>
              <th class="num">输出</th>
              <th class="name">质量</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in payload.why" :key="row.source">
              <td class="name">{{ row.label }}</td>
              <td class="num">{{ formatCount(row.records) }}</td>
              <td class="num">{{ formatCount(row.miss) }}</td>
              <td class="num">{{ formatCount(row.cache_read) }}</td>
              <td class="num">{{ formatCount(row.cache_create) }}</td>
              <td class="num">{{ formatCount(row.output) }}</td>
              <td class="name">
                {{ [qualityCaption(row.quality), derivationCaption(row.derivation)].filter(Boolean).join(' · ') }}
              </td>
            </tr>
          </tbody>
        </table>
      </details>

      <details v-if="payload.by_source_vendor?.length" class="cross">
        <summary>工具 × 厂家</summary>
        <table>
          <thead>
            <tr>
              <th class="name">工具</th>
              <th class="name">厂家</th>
              <th class="num">未命中</th>
              <th class="num">缓存读</th>
              <th class="num">缓存写</th>
              <th class="num">输出</th>
              <th class="num">合计</th>
              <th class="num">请求</th>
              <th class="name">质量</th>
              <th class="num">估价</th>
            </tr>
          </thead>
          <tbody>
            <tr v-for="row in payload.by_source_vendor" :key="row.source + row.vendor">
              <td class="name">{{ row.source_label }}</td>
              <td class="name">{{ row.vendor_label }}</td>
              <td class="num">{{ sourceVendorCell(row.miss_m, row) }}</td>
              <td class="num">{{ sourceVendorCell(row.cache_read_m, row) }}</td>
              <td class="num">{{ sourceVendorCell(row.cache_create_m, row) }}</td>
              <td class="num">{{ sourceVendorCell(row.output_m, row) }}</td>
              <td class="num">{{ sourceVendorCell(row.total_m, row) }}</td>
              <td class="num">{{ formatCount(row.requests) }}</td>
              <td class="name">{{ qualityCaption(row.quality || '') || '—' }}</td>
              <td class="num">{{ costCaption(row) || '—' }}</td>
            </tr>
          </tbody>
        </table>
      </details>

      <p v-if="payload.errors.length" class="err">{{ payload.errors.join(' · ') }}</p>
    </template>
    </template>
  </div>
</template>
