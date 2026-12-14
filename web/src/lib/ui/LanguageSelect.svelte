<script lang="ts">
  import { language, setLanguage, t } from '../i18n.svelte'
</script>

<label class="inline-flex shrink-0 items-center gap-1 text-xs text-text-muted">
  <span class="sr-only">{t('Language')}</span>
  <select
    class="h-9 max-w-24 rounded-lg border border-border bg-surface px-1.5 text-xs text-text-main focus-visible:outline-2 focus-visible:outline-brand-500"
    value={language()}
    onchange={(event) => setLanguage(event.currentTarget.value === 'en' ? 'en' : 'vi')}
  >
    <option value="vi" lang="vi">Tiếng Việt</option>
    <option value="en" lang="en">English</option>
  </select>
</label>
