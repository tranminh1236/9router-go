<script lang="ts">
  import { api, type HeadroomUsage } from '../../api/client'
  import { t, locale } from '../../lib/i18n.svelte'
  import type { Period } from './types'

  let { period }: { period: Period } = $props()
  let data = $state<HeadroomUsage | null>(null)
  let error = $state(false)
  let loading = $state(true)
  $effect(() => {
    const selected = period
    let active = true
    loading = true
    error = false
    api.getHeadroomUsage(selected).then((value) => {
      if (active) data = value
    }).catch(() => {
      if (active) { data = null; error = true }
    }).finally(() => { if (active) loading = false })
    return () => { active = false }
  })
  const fmt = (value: number) => value.toLocaleString(locale())
</script>

<section class="rounded-2xl border border-border bg-surface p-5 shadow-sm" aria-label={t('Headroom Go token savings')}>
  <div class="flex flex-wrap items-baseline justify-between gap-2">
    <h2 class="font-headline text-base font-bold text-text-main">{t('Headroom Go token savings')}</h2>
    <span class="text-xs text-text-muted">{t('Go gateway only · estimated tokens (bytes ÷ 4)')}</span>
  </div>
  {#if loading}
    <p class="mt-4 text-sm text-text-muted">{t('Loading Headroom usage…')}</p>
  {:else if error}
    <p class="mt-4 text-sm text-red-500">{t('Could not load Headroom usage.')}</p>
  {:else if !data || data.requests === 0}
    <p class="mt-4 text-sm text-text-muted">{t('No Headroom Go data for this period. Older history cannot be reconstructed.')}</p>
  {:else}
    <div class="mt-4 grid grid-cols-2 gap-4 sm:grid-cols-4">
      <div><p class="text-xs text-text-muted">{t('Estimated tokens saved')}</p><p class="text-3xl font-bold text-emerald-500">{fmt(data.savedTokens)}</p></div>
      <div><p class="text-xs text-text-muted">{t('Before compression')}</p><p class="text-xl font-semibold text-text-main">{fmt(data.beforeTokens)}</p></div>
      <div><p class="text-xs text-text-muted">{t('After compression')}</p><p class="text-xl font-semibold text-text-main">{fmt(data.afterTokens)}</p></div>
      <div><p class="text-xs text-text-muted">{t('Total reduction · successful requests')}</p><p class="text-xl font-semibold text-text-main">{data.reductionPct.toLocaleString(locale(), { maximumFractionDigits: 1 })}% · {fmt(data.requests)}</p></div>
    </div>
  {/if}
  <p class="mt-3 text-xs text-text-muted">{t('Node traffic is separate and requires its own integration to appear here.')}</p>
</section>
