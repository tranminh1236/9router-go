import { afterAll, beforeAll, expect, test } from 'bun:test'
import { join } from 'node:path'
import { startDashboard, type Dashboard } from './harness'

const shotDir = process.env.PARITY_UI_SHOTS
const base = process.env.PARITY_UI_BASE === '1'
let app: Dashboard

beforeAll(async () => {
  app = await startDashboard(0, { binary: process.env.PARITY_UI_BINARY })
}, 60_000)

afterAll(async () => {
  await app?.stop()
})

test('Combo saves reordered members and preserves its fallback strategy', async () => {
  const { page, baseURL } = app
  const name = 'parity-order-fixture'
  const models = ['openai/gpt-4o', 'deepseek/deepseek-chat']
  const created = await page.request.post(`${baseURL}/api/combos`, {
    data: { name, kind: 'llm', models, strategy: 'fallback' },
  })
  expect(created.ok()).toBe(true)
  for (const provider of ['openai', 'deepseek']) {
    const connection = await page.request.post(`${baseURL}/api/connections`, {
      data: { provider, name: `Fixture ${provider}`, apiKey: `fixture-${provider}` },
    })
    expect(connection.ok()).toBe(true)
    if (provider === 'openai') {
      const { id } = await connection.json()
      const updated = await page.request.put(`${baseURL}/api/connections/${id}`, { data: { isActive: false } })
      expect(updated.ok()).toBe(true)
    }
  }
  await page.goto(`${baseURL}/dashboard/combos`)
  await page.getByRole('button', { name: 'Combo actions', exact: true }).last().click()
  await page.getByRole('menuitem', { name: 'Edit', exact: true }).click()
  const dialog = page.getByRole('dialog', { name: 'Edit Combo' })
  if (shotDir) await dialog.screenshot({ path: join(shotDir, `combo-${base ? 'before' : 'after'}.png`) })
  await dialog.getByRole('button', { name: /Move .* up/ }).last().click()
  const saved = page.waitForResponse(response => /\/api\/combos\//.test(response.url()) && response.request().method() === 'PUT')
  await dialog.getByRole('button', { name: 'Save', exact: true }).click()
  expect((await saved).ok()).toBe(true)

  await page.reload()
  const listing = await page.request.get(`${baseURL}/api/combos`)
  const rows: { name: string; models: string; strategy: string }[] = await listing.json()
  const stored = rows.find(row => row.name === name)
  expect(stored?.strategy).toBe('fallback')
  expect(JSON.parse(stored?.models ?? '[]')).toEqual([...models].reverse())
}, 60_000)

test('Combo picker hides an inactive provider while keeping an active one', async () => {
  const { page } = app
  await page.getByRole('button', { name: 'Combo actions', exact: true }).last().click()
  await page.getByRole('menuitem', { name: 'Edit', exact: true }).click()
  await page.getByRole('button', { name: 'Add Models Manually' }).click()
  const picker = page.getByRole('dialog', { name: 'Add Model to Combo' })
  await picker.getByText('DeepSeek', { exact: true }).waitFor()
  if (shotDir) await picker.screenshot({ path: join(shotDir, `picker-${base ? 'before' : 'after'}.png`) })
  expect(await picker.getByText('OpenAI', { exact: true }).count()).toBe(0)
}, 60_000)

test('Token Saver reports an unavailable external proxy in VI and EN', async () => {
  const { page, baseURL } = app
  const configured = await page.request.patch(`${baseURL}/api/settings`, {
    data: { headroomEngine: 'external' },
  })
  expect(configured.ok()).toBe(true)
  await page.route('**/api/headroom/status', route =>
    route.fulfill({ status: 503, json: { error: 'fixture unavailable' } }),
  )
  await page.goto(`${baseURL}/dashboard/token-saver`)
  const status = page.getByText("Status unavailable", { exact: true })
  if (base && shotDir) {
    const oldStatus = page.getByText("Not installed", { exact: true })
    await oldStatus.waitFor()
    await oldStatus.locator("..").screenshot({ path: join(shotDir, "headroom-before.png") })
  }
  await status.waitFor({ timeout: 4000 })
  if (shotDir) await status.locator("..").screenshot({ path: join(shotDir, "headroom-after.png") })
  await page.getByRole('combobox', { name: 'Language' }).selectOption('vi')
  await page.getByText('Không lấy được trạng thái', { exact: true }).waitFor()
  expect(await page.locator('html').getAttribute('lang')).toBe('vi')
  await page.reload()
  await page.getByText('Không lấy được trạng thái', { exact: true }).waitFor()
  await page.getByRole('combobox', { name: 'Ngôn ngữ' }).selectOption('en')
  await page.getByText('Status unavailable', { exact: true }).waitFor()
  expect(await page.locator('html').getAttribute('lang')).toBe('en')
}, 60_000)

test('catalog and Combo picker agree on wildcard, exact and unmatched exclusions', async () => {
  const { page, baseURL } = app
  const connection = await page.request.post(`${baseURL}/api/connections`, {
    data: { provider: 'openai', name: 'Wildcard fixture', apiKey: 'fixture-wildcard' },
  })
  expect(connection.ok()).toBe(true)
  const keyResponse = await page.request.post(`${baseURL}/api/keys`, { data: { name: 'Catalog fixture' } })
  expect(keyResponse.ok()).toBe(true)
  const { key } = await keyResponse.json()
  for (const [bucket, entry, groupVisible, modelVisible] of [
    ['openai', 'openai/*', false, false], ['openai', '*', false, false],
    ['openai', ' openai/* ', false, false], ['openai', 'oa/*', true, true],
    ['oa', '*', false, false], ['oa', ' oa/* ', false, false],
    ['openai', 'openai/gpt-4o', true, false], ['openai', 'openai/gpt-4*', true, true],
  ] as const) {
    for (const key of ["openai", "oa"]) {
      const saved = await page.request.put(`${baseURL}/api/models/disabled/${key}`, {
        data: { disabledModels: key === bucket ? [entry] : [] },
      })
      expect(saved.ok()).toBe(true)
    }
    const catalog = await page.request.get(`${baseURL}/v1/models`, {
      headers: { Authorization: `Bearer ${key}` },
    })
    expect(catalog.ok()).toBe(true)
    const { data } = await catalog.json() as { data: { id: string }[] }
    expect(data.some(({ id }) => id.startsWith('openai/'))).toBe(groupVisible)
    expect(data.some(({ id }) => id === 'openai/gpt-4o')).toBe(modelVisible)

    await page.goto(`${baseURL}/dashboard/combos`)
    await page.getByRole('button', { name: 'Combo actions', exact: true }).last().click()
    await page.getByRole('menuitem', { name: 'Edit', exact: true }).click()
    const editor = page.getByRole('dialog', { name: 'Edit Combo' })
    await editor.getByText('openai/gpt-4o', { exact: true }).waitFor()
    const loaded = page.waitForResponse(response => new URL(response.url()).pathname === '/api/models/disabled')
    await editor.getByRole('button', { name: 'Add Models Manually' }).click()
    expect((await loaded).ok()).toBe(true)
    const picker = page.getByRole('dialog', { name: 'Add Model to Combo' })
    await picker.getByText('DeepSeek', { exact: true }).waitFor()
    await picker.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))))
    expect(await picker.getByText('OpenAI', { exact: true }).count()).toBe(Number(groupVisible))
    expect(await picker.getByText(/^GPT[- ]4o$/i).count()).toBe(Number(modelVisible))
    if (shotDir && entry === 'openai/*') {
      await picker.screenshot({ path: join(shotDir, 'picker-qualified-wildcard.png') })
    }
  }
}, 60_000)
