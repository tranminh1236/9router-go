<script lang="ts">
  import { onMount } from 'svelte'
  import {
    loopbackPeerOrigin,
    OAUTH_CHANNEL,
    parseCallbackURL,
    writeCallback,
  } from '../../lib/oauth-handoff'
  import { copyToClipboard } from '../../lib/clipboard'
  import { t } from '../../lib/i18n.svelte'

  let status = $state<'working' | 'ok' | 'error'>('working')
  let error = $state('')
  let raw = $state('')
  let countdown = $state(0)

  function store() {
    return typeof window !== 'undefined' ? window.localStorage : null
  }

  onMount(() => {
    const ls = store()
    const parsed = parseCallbackURL(window.location.href)
    if (parsed.error) {
      status = 'error'
      error = parsed.error + (parsed.errorDesc ? ` — ${parsed.errorDesc}` : '')
      // Tetap teruskan ke dashboard agar modal menampilkan errornya.
      if (ls) writeCallback(ls, { state: parsed.state, raw: '', error: parsed.error, errorDesc: parsed.errorDesc })
    } else if (parsed.raw) {
      status = 'ok'
      raw = parsed.raw
      const payload = { state: parsed.state, raw: parsed.raw }
      if (ls) writeCallback(ls, payload)
      try {
        const bc = new BroadcastChannel(OAUTH_CHANNEL)
        bc.postMessage({ ...payload, at: Date.now() })
        bc.close()
      } catch {
        /* BroadcastChannel unavailable — the dashboard falls back to polling/storage events */
      }
      if (window.opener) {
        const origins = [window.location.origin, 'http://localhost:1455']
        const peer = loopbackPeerOrigin(window.location.origin)
        if (peer) origins.push(peer)
        for (const origin of origins) {
          try {
            window.opener.postMessage({
              type: 'oauth_callback',
              data: { ...payload, code: payload.raw, error: '', errorDescription: '' },
            }, origin)
          } catch {
            /* opener may have navigated away */
          }
        }
      }
      // This tab was opened via window.open, so it may close itself.
      countdown = 3
      const timer = setInterval(() => {
        countdown -= 1
        if (countdown <= 0) {
          clearInterval(timer)
          window.close()
        }
      }, 1000)
    } else {
      status = 'error'
    }
  })

  function copyRaw() {
    if (!raw) return
    copyToClipboard(raw).catch(() => {})
  }
</script>

<div class="min-h-screen flex items-center justify-center bg-bg p-4">
  <div class="max-w-xl w-full rounded-xl border border-border bg-surface-1 p-6 text-center">
    {#if status === 'working'}
      <p role="status" class="text-text-muted">{t('Processing callback…')}</p>
    {:else if status === 'ok'}
      <p role="status" class="text-lg font-semibold text-green-500">{t('Login successful!')}</p>
      <p class="text-xs text-text-muted mt-1">
        {countdown > 0
          ? t('This tab closes automatically in {count}…', { count: countdown })
          : t('This tab can be closed.')}
        {t('The connection is processed automatically in the dashboard tab.')}
      </p>
      {#if raw}
        <button
          type="button"
          onclick={copyRaw}
          class="mt-4 px-4 py-2 text-xs font-semibold rounded-lg bg-surface-2 hover:bg-surface-3 border border-border cursor-pointer"
        >
          {t('Copy manually (if auto-submit fails)')}
        </button>
      {/if}
    {:else}
      <div role="alert" class="break-words">
        <p class="text-lg font-semibold text-red-500">{t('Callback failed')}</p>
        <p class="text-sm text-text-muted mt-2">
          {error
            ? t('Login failed: {error}', { error })
            : t('No code in this URL. Repeat the login from the dashboard.')}
        </p>
      </div>
      <p class="text-xs text-text-muted mt-1">{t('Close this tab and repeat the login from the dashboard.')}</p>
    {/if}
  </div>
</div>
