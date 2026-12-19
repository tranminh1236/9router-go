import { afterAll, beforeAll, describe, expect, test } from 'bun:test'
import type { Page } from '@playwright/test'
import { startDashboard, type Dashboard } from './harness'

let app: Dashboard
let page: Page
beforeAll(async () => { app = await startDashboard(20518); page = app.page }, 90_000)
afterAll(async () => { await app.stop() })

describe('provider header editor', () => {
  test('Command Code prefill, save and reopen; empty registry provider', async () => {
    await page.goto(`${app.baseURL}/dashboard/providers/commandcode`)
    await page.getByRole('button', { name: 'Custom headers' }).first().click()
    const dialog = page.getByRole('dialog', { name: 'Custom headers' })
    await page.waitForFunction(() => document.querySelectorAll('[role="dialog"] input[aria-label^="Header name"]').length === 5)
    const nameInputs = dialog.locator('input[aria-label^="Header name"]')
    const names = await Promise.all(Array.from({ length: await nameInputs.count() }, (_, i) => nameInputs.nth(i).inputValue()))
    expect(names).toHaveLength(5)
    const userAgent = names.indexOf('User-Agent') + 1
    const version = names.indexOf('x-command-code-version') + 1
    expect(userAgent).toBeGreaterThan(0)
    expect(version).toBeGreaterThan(0)
    expect(await dialog.getByLabel(`Header value ${userAgent}`).inputValue()).toBe('cli')
    await dialog.getByLabel(`Header value ${version}`).fill('1.98.1')
    await dialog.getByRole('button', { name: 'Save headers' }).click()
    expect(await dialog.getByRole('status').innerText()).toBe('Saved.')
    await dialog.getByRole('button', { name: 'Close' }).last().click()
    await page.getByRole('button', { name: 'Custom headers' }).first().click()
    expect(await page.getByRole('dialog').getByLabel(`Header value ${version}`).inputValue()).toBe('1.98.1')
    const saved = await page.evaluate(async () => (await (await fetch('/api/providers/commandcode/overrides')).json()).headers)
    expect(saved).toEqual({ 'X-Command-Code-Version': '1.98.1' })
    await page.goto(`${app.baseURL}/dashboard/providers/deepseek`)
    await page.getByRole('button', { name: 'Custom headers' }).first().click()
    expect(await page.getByRole('dialog').getByLabel('Header name 1').inputValue()).toBe('')
  }, 60_000)
})
