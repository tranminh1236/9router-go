<script lang="ts">
  import { t } from '../../lib/i18n.svelte'
  import Button from "../../lib/ui/Button.svelte"
  import Card from '../../lib/ui/Card.svelte'
  import Modal from '../../lib/ui/Modal.svelte'
  import Toggle from '../../lib/ui/Toggle.svelte'
  import { api, type Settings, type PromptPreset } from '../../api/client'

  let { settings, onRefresh }: { settings: Settings; onRefresh?: () => void } = $props()
  let config = $derived(settings.customPromptConfig ?? (
    settings.customPrompt?.trim()
      ? { active: 'Default', presets: [{ name: 'Default', system: settings.customPrompt, pairs: [] }] }
      : { active: '', presets: [] }
  ))
  let draft = $state<PromptPreset | null>(null)
  let original = $state('')
  let confirmDelete = $state(false)
  let busy = $state(false)
  let error = $state('')

  function edit(preset?: PromptPreset, duplicate = false) {
    error = ''
    original = duplicate ? '' : preset?.name ?? ''
    draft = {
      name: duplicate ? '' : preset?.name ?? '',
      system: preset?.system ?? '',
      pairs: preset?.pairs.map(pair => ({ ...pair })) ?? [],
    }
  }

  async function save(updates: Partial<Settings>) {
    busy = true
    error = ''
    try {
      await api.patchSettings(updates)
      draft = null
      confirmDelete = false
      onRefresh?.()
    } catch (err) {
      error = err instanceof Error ? err.message : 'Could not save preset'
    } finally {
      busy = false
    }
  }

  function saveDraft() {
    if (!draft) return
    const name = draft.name.trim()
    if (!name) { error = 'Enter a preset name'; return }
    if (config.presets.some(p => p.name !== original && p.name.toLowerCase() === name.toLowerCase())) {
      error = 'Preset names must be unique'
      return
    }
    if (draft.pairs.some(p => !p.user.trim() || !p.assistant.trim())) {
      error = 'Complete both messages in each pair'
      return
    }
    const preset = { ...draft, name }
    const presets = original
      ? config.presets.map(p => p.name === original ? preset : p)
      : [...config.presets, preset]
    void save({ customPromptConfig: { active: name, presets } })
  }

  function remove() {
    const presets = config.presets.filter(p => p.name !== config.active)
    void save({ customPromptConfig: { active: presets[0]?.name ?? '', presets } })
  }

  let active = $derived(config.presets.find(p => p.name === config.active))
</script>

<Card>
  <div class="space-y-3">
    <div class="flex items-center justify-between gap-3">
      <h3 class="font-semibold">{t('Custom prompt presets')}</h3>
      <Toggle checked={settings.customPromptEnabled === true} disabled={busy} label={t("Custom prompt presets")}
        onChange={() => save({ customPromptEnabled: !settings.customPromptEnabled })} />
    </div>
    <p class="text-sm text-text-muted">{t('Add a system prompt and example conversations before the original messages.')}</p>
    <p class="text-sm text-text-muted">{t('The active preset is sent to AI providers. Do not include secrets.')}</p>
    {#if active}
      <label class="grid gap-1 text-sm">
        {t('Active preset')}
        <select class="w-full rounded-lg border border-border bg-surface p-2" value={config.active}
          disabled={busy} onchange={e => save({ customPromptConfig: { ...config, active: e.currentTarget.value } })}>
          {#each config.presets as preset (preset.name)}
            <option value={preset.name}>{preset.name}</option>
          {/each}
        </select>
      </label>
    {:else}
      <p class="text-sm text-text-muted">{t('No presets yet')}</p>
    {/if}
    <div class="flex flex-wrap gap-2">
      <Button disabled={busy} onclick={() => edit()}>{t('New preset')}</Button>
      {#if active}
        <Button variant="secondary" disabled={busy} onclick={() => edit(active)}>{t('Edit preset')}</Button>
        <Button variant="secondary" disabled={busy} onclick={() => edit(active, true)}>{t('Duplicate')}</Button>
        <Button variant="secondary" disabled={busy} onclick={() => { error = ''; confirmDelete = true }}>{t('Delete preset')}</Button>
      {/if}
    </div>
    {#if error && !draft && !confirmDelete}<p class="text-sm text-red-500" role="alert">{t(error)}</p>{/if}
  </div>
</Card>

{#if draft}
  <Modal isOpen title={t(original ? 'Edit preset' : 'New preset')} size="lg" onClose={() => { if (!busy) draft = null }}>
    <form class="space-y-3" onsubmit={event => { event.preventDefault(); saveDraft() }}>
      <label class="grid gap-1">
        {t('Preset name')}
        <input class="w-full rounded-lg border border-border bg-surface p-2" bind:value={draft.name} disabled={busy} />
      </label>
      <label class="grid gap-1">
        {t('System prompt (optional)')}
        <textarea class="w-full rounded-lg border border-border bg-surface p-2" bind:value={draft.system} disabled={busy}></textarea>
      </label>
      {#each draft.pairs as pair, index}
        <fieldset class="space-y-2 rounded-lg border border-border p-2">
          <legend>{t('Pair')} {index + 1}</legend>
          <label class="grid gap-1">
            {t('User')}
            <textarea class="w-full rounded-lg border border-border bg-surface p-2" bind:value={pair.user} disabled={busy}></textarea>
          </label>
          <label class="grid gap-1">
            {t('Assistant')}
            <textarea class="w-full rounded-lg border border-border bg-surface p-2" bind:value={pair.assistant} disabled={busy}></textarea>
          </label>
          <Button type="button" variant="secondary" disabled={busy}
            onclick={() => draft?.pairs.splice(index, 1)}>{t('Remove pair')}</Button>
        </fieldset>
      {/each}
      {#if error}<p class="text-sm text-red-500" role="alert">{t(error)}</p>{/if}
      <div class="flex flex-wrap gap-2">
        <Button type="button" variant="secondary" disabled={busy}
          onclick={() => draft?.pairs.push({ user: '', assistant: '' })}>{t('Add pair')}</Button>
        <Button type="submit" disabled={busy}>{t('Save and activate')}</Button>
      </div>
    </form>
  </Modal>
{/if}

<Modal isOpen={confirmDelete} title={t('Delete preset')} onClose={() => { if (!busy) confirmDelete = false }}>
  <p class="mb-3">{t('Delete this preset and all its message pairs? The first remaining preset will become active.')}</p>
  {#if error}<p class="text-sm text-red-500" role="alert">{t(error)}</p>{/if}
  <Button variant="secondary" disabled={busy} onclick={remove}>{t('Delete preset')}</Button>
</Modal>
