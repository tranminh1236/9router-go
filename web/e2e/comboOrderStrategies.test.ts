/**
 * The four order-only combo strategies, driven through the real dashboard.
 *
 * The strategies are only reachable if the operator can pick one, and a
 * `<option>` is exactly the kind of visible change a green type-check does not
 * prove (AGENTS.md §6.H). This drives the built binary in Chromium, creates a
 * throwaway combo, asserts each option is present and selectable in the
 * per-combo strategy picker, and captures the card when asked.
 *
 * The `before` state is the base binary with CAPTURE_SCREENSHOTS=1 E2E_BASE=1;
 * the base run skips the assertions (the options don't exist there) and captures
 * the picker with only the original entries.
 */

import { afterAll, beforeAll, describe, expect, test } from 'bun:test'
import { mkdirSync } from 'node:fs'
import { join, resolve } from 'node:path'
import type { Page } from '@playwright/test'
import { startDashboard, type Dashboard } from './harness'

const PORT = 20492
const COMBO_NAME = 'e2e-strategies'
const REPO_ROOT = resolve(import.meta.dirname, '..', '..')
const SHOTS = join(REPO_ROOT, 'docs', 'screenshots')
const CAPTURE = process.env.CAPTURE_SCREENSHOTS === '1'
const BASE = process.env.E2E_BASE === '1'

let app: Dashboard
let page: Page

/** The strategy select inside the seeded combo's card. */
function strategySelect(page: Page) {
  return page.locator('div.rounded-\\[14px\\]').filter({ hasText: COMBO_NAME }).getByRole('combobox').first()
}

beforeAll(async () => {
  app = await startDashboard(PORT)
  page = app.page
  const created = await page.request.post(`${app.baseURL}/api/combos`, {
    data: { name: COMBO_NAME, kind: 'llm', models: ['deepseek/deepseek-chat'], strategy: 'fallback' },
  })
  expect(created.ok()).toBe(true)
  await page.goto(`${app.baseURL}/dashboard/combos`)
  await strategySelect(page).waitFor({ state: 'visible', timeout: 30_000 })
}, 120_000)

afterAll(async () => {
  await app.stop()
})

describe('order-only combo strategies', () => {
  test('the strategy picker offers lkgp, least-used, random, strict-random', async () => {
    if (BASE) return
    const values = await strategySelect(page).locator('option').evaluateAll(options => options.map(option => option.getAttribute('value')))
    for (const value of ['lkgp', 'least-used', 'random', 'strict-random']) {
      expect(values.filter(option => option === value)).toHaveLength(1)
    }
  })

  test('selecting lkgp binds the value', async () => {
    if (BASE) return
    const sel = strategySelect(page)
    await sel.selectOption('lkgp')
    await expect(sel.inputValue()).resolves.toBe('lkgp')
    await expect(sel.locator('option:checked').innerText()).resolves.toContain('Last Known Good')
    if (CAPTURE) {
      mkdirSync(SHOTS, { recursive: true })
      await sel.locator('xpath=ancestor::div[contains(@class,"rounded-")][1]').screenshot({
        path: join(SHOTS, '1627-combo-strategies-after.png'),
      })
    }
  })

  test('the original strategies are unchanged', async () => {
    const sel = strategySelect(page)
    const values = await sel.locator('option').evaluateAll(options => options.map(option => option.getAttribute('value')))
    for (const value of ['fallback', 'round-robin', 'sticky', 'capacity', 'cascade']) {
      expect(values.filter(option => option === value)).toHaveLength(1)
    }
    if (CAPTURE && BASE) {
      mkdirSync(SHOTS, { recursive: true })
      await sel.locator('xpath=ancestor::div[contains(@class,"rounded-")][1]').screenshot({
        path: join(SHOTS, '1627-combo-strategies-before.png'),
      })
    }
  })
})