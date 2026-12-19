export interface HeaderRow { key: string; value: string }

// A legacy override may spell a registry name differently. Keep one effective
// row and compare by HTTP's case-insensitive field-name rule.
export function effectiveHeaderRows(builtin: Record<string, string>, overrides: Record<string, string>): HeaderRow[] {
  const rows = Object.entries(builtin).map(([key, value]) => ({ key, value }))
  for (const [key, value] of Object.entries(overrides)) {
    const index = rows.findIndex((row) => row.key.toLowerCase() === key.toLowerCase())
    if (index >= 0) rows[index] = { key: rows[index].key, value }
    else rows.push({ key, value })
  }
  return rows.length ? rows : [{ key: '', value: '' }]
}

export function changedHeaders(rows: HeaderRow[], builtin: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = {}
  for (const row of rows) {
    const key = row.key.trim()
    if (!key || !row.value) continue
    const defaultName = Object.keys(builtin).find((name) => name.toLowerCase() === key.toLowerCase())
    if (defaultName && builtin[defaultName] === row.value) continue
    out[key] = row.value
  }
  return out
}
