<script lang="ts">
  import { onMount } from 'svelte'
  import { api, type SystemVersionInfo } from '../../api/client'
  import { t } from '../../lib/i18n.svelte'
  import Card from '../../lib/ui/Card.svelte'

  const releaseRepository = 'tranminh1236/9router-go'

  let version = $state<SystemVersionInfo | null>(null)
  let failed = $state(false)

  onMount(() => {
    void api.getSystemVersion().then((info) => (version = info)).catch(() => (failed = true))
  })
</script>

<Card padding="md" class="min-w-0 space-y-3">
  <h2 class="border-b border-border pb-2 text-sm font-bold text-text-main">{t('About')}</h2>
  <dl class="grid gap-2 text-xs sm:grid-cols-[minmax(8rem,auto)_minmax(0,1fr)]">
    {#if version}
      <dt class="text-text-muted">{t('Go build')}</dt>
      <dd>{version.currentVersion}</dd>
      {#if version.releaseTag}
        <dt class="text-text-muted">{t('Go release')}</dt>
        <dd>{version.releaseTag}</dd>
      {/if}
      <dt class="text-text-muted">{t('Build SHA')}</dt>
      <dd class="break-all font-mono">{version.buildSha || t('Build identity unavailable')}</dd>
    {/if}
    <dt class="text-text-muted">{t('Node compatibility baseline')}</dt>
    <dd>{version?.nodeTag || t('Node baseline unavailable')}</dd>
    <dt class="text-text-muted">{t('Node Git SHA')}</dt>
    <dd class="break-all font-mono">
      {#if version?.nodeSha}
        <a class="underline" href={`https://github.com/decolua/9router/tree/${version.nodeSha}`}>{version.nodeSha}</a>
      {:else}
        {t('Node baseline unavailable')}
      {/if}
    </dd>
    <dt class="text-text-muted">{t('UI acceptance')}</dt>
    <dd>{t('Pending browser QA and independent review')}</dd>
    <dt class="text-text-muted">{t('Release repository')}</dt>
    <dd class="break-all">
      <a class="underline" href={`https://github.com/${releaseRepository}/releases`}>{releaseRepository}</a>
    </dd>
  </dl>
  {#if !version}
    <p class="text-xs text-text-muted" role="status">
      {failed ? t('Unable to load build information') : t('Loading build information…')}
    </p>
  {/if}
</Card>
