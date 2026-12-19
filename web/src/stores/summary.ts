import { defineStore } from 'pinia'
import { fetchSummary, rescan } from '../api'
import { isUnauthorized } from '../hosted/account'
import { formatScannedAt, type ScanProgress } from '../firing'
import { acceptPeriod } from '../periodSeq'
import type { PeriodId, SummaryPayload } from '../types'

export const useSummaryStore = defineStore('summary', {
  state: () => ({
    payload: null as SummaryPayload | null,
    error: '',
    loading: false,
    scannedAt: '',
    progress: null as ScanProgress | null,
    period: 'all' as PeriodId,
    periodSeq: 0,
    pendingPeriod: null as PeriodId | null,
  }),
  actions: {
    display(period: PeriodId, payload: SummaryPayload) {
      // Object-form $patch would retain optional fields from the old period.
      this.$patch(state => {
        state.period = period
        state.payload = payload
        state.scannedAt = formatScannedAt(payload.scanned_at)
        state.error = ''
      })
    },
    async hydrate() {
      await this.readPeriod(this.period)
    },
    async setPeriod(period: PeriodId) {
      // During the first scan the selected window can change before any
      // summary exists. Let that scan finish and load the latest selection.
      if (this.loading && !this.payload) {
        this.period = period
        return
      }
      if (this.period === period && this.payload) {
        if (this.pendingPeriod) {
          this.periodSeq++
          this.pendingPeriod = null
        }
        return
      }
      await this.readPeriod(period)
    },
    async reloadQuiet() {
      if (this.loading || this.pendingPeriod) return
      await this.readPeriod(this.period, true)
    },
    async readPeriod(period: PeriodId, quiet = false) {
      const n = ++this.periodSeq
      this.pendingPeriod = period
      try {
        const next = await fetchSummary(period)
        if (!acceptPeriod(this.periodSeq, n)) return
        if (next.scanned_at) {
          this.display(period, next)
          return
        }
      } catch (err) {
        if (!acceptPeriod(this.periodSeq, n) || isUnauthorized(err) || quiet) return
        this.error = err instanceof Error ? err.message : String(err)
      } finally {
        if (acceptPeriod(this.periodSeq, n)) this.pendingPeriod = null
      }
      if (!quiet && !this.payload?.scanned_at) {
        this.period = period
        await this.refresh()
      }
    },
    async refresh() {
      if (this.loading) return
      this.pendingPeriod = null
      this.loading = true
      this.error = ''
      const n = ++this.periodSeq
      this.progress = {
        source: '',
        label: '正在读本机账本…',
        index: 1,
        total: 1,
        status: 'reading',
      }
      try {
        const next = await rescan((p) => {
          this.progress = p
        })
        // During a cold start there may still be no displayed payload.
        // A second click while fetching that first window must win too.
        while (acceptPeriod(this.periodSeq, n)) {
          const period = this.period
          try {
            const result = period === 'all' ? next : await fetchSummary(period)
            if (period !== this.period) continue
            if (acceptPeriod(this.periodSeq, n)) this.display(period, result)
            return
          } catch (err) {
            if (period === this.period) throw err
          }
        }
      } catch (err) {
        if (!acceptPeriod(this.periodSeq, n)) return
        if (!isUnauthorized(err)) {
          this.error = err instanceof Error ? err.message : String(err)
        }
      } finally {
        this.loading = false
        this.progress = null
      }
    },
  },
})
