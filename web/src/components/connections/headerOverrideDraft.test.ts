import { describe, expect, test } from 'bun:test'
import { changedHeaders, effectiveHeaderRows } from './headerOverrideDraft'

const commandCode = {
  'User-Agent': 'cli',
  'x-command-code-version': '1.88.5',
  'x-cli-environment': 'production',
  'x-cli-surface': 'cli',
  'x-taste-learning': 'false',
}

describe('provider header editor', () => {
  test('prefills five Command Code defaults and saves only changed version', () => {
    const rows = effectiveHeaderRows(commandCode, {})
    expect(rows).toHaveLength(5)
    rows[1].value = '1.98.1'
    expect(changedHeaders(rows, commandCode)).toEqual({ 'x-command-code-version': '1.98.1' })
    expect(effectiveHeaderRows(commandCode, changedHeaders(rows, commandCode))[1].value).toBe('1.98.1')
  })
  test('old override casing replaces a default and survives reopen', () => {
    const rows = effectiveHeaderRows(commandCode, { 'X-Command-Code-Version': '1.98.1' })
    expect(rows).toHaveLength(5)
    expect(changedHeaders(rows, commandCode)).toEqual({ 'x-command-code-version': '1.98.1' })
  })
  test('provider without defaults starts blank and saves custom values', () => {
    const rows = effectiveHeaderRows({}, {})
    expect(rows).toEqual([{ key: '', value: '' }])
    expect(changedHeaders([{ key: 'X-Team', value: 'lab' }], {})).toEqual({ 'X-Team': 'lab' })
  })
})
