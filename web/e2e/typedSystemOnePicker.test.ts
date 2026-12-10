import { afterAll, beforeAll, expect, test } from 'bun:test'

import { startDashboard, type Dashboard } from './harness'

const SLOW = 30_000
let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(20571)
}, SLOW)

afterAll(async () => {
  await app?.stop()
})

test('the Smart Router picker saves the typed model through a chat and alias collision', async () => {
  const { page, baseURL } = app
  const connection = await page.request.post(baseURL + '/api/connections', {
    data: { provider: 'opencode-go', authType: 'apikey', name: 'Picker Fixture', apiKey: 'fixture-only' },
  })
  expect(connection.ok()).toBe(true)

  for (const [type, name] of [
    ['llm', 'Picker Fixture Chat'],
    ['systemone', 'Picker Fixture Router'],
  ]) {
    const response = await page.request.post(baseURL + '/api/models/custom', {
      data: { providerAlias: 'ocg', id: 'picker-fixture', type, name },
    })
    expect(response.ok()).toBe(true)
  }
  const alias = await page.request.put(baseURL + '/api/models/alias', {
    data: { alias: 'picker-fixture-alias', model: 'ocg/picker-fixture' },
  })
  expect(alias.ok()).toBe(true)
  const combo = await page.request.post(baseURL + '/api/combos', {
    data: { name: 'picker-fixture-combo', kind: 'llm', strategy: 'smart', models: ['groq/qwen3-32b'] },
  })
  expect(combo.ok()).toBe(true)

  await page.goto(baseURL + '/dashboard/combos')
  await page.locator('select').filter({ has: page.locator('option[value=smart]') }).last().selectOption('smart')
  const picker = page.getByTitle('Pick the System One model that decides model routing')
  await picker.click()
  await page.getByPlaceholder(/Search models/i).fill('picker-fixture')
  const dialog = page.getByRole('dialog')
  const typed = dialog.getByRole('button', { name: /Picker Fixture Router/i })
  await typed.waitFor({ timeout: 8_000 })
  expect(await typed.count()).toBe(1)
  expect(await dialog.getByRole('button', { name: /Picker Fixture Chat|picker-fixture-alias/i }).count()).toBe(0)
  await typed.click()
  await page.waitForFunction(async () => {
    const settings = await (await fetch('/api/settings')).json()
    return settings.comboStrategies?.['picker-fixture-combo']?.routerModel === 'ocg/picker-fixture'
  })
  await page.reload()
  await picker.filter({ hasText: 'ocg/picker-fixture' }).waitFor()
}, SLOW)
