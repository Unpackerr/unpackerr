import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import { describe, expect, it } from 'vitest'

const allowed = new Set([
  'lib/i18n/Translate.svelte',
  'components/Input.svelte',
  'components/fileBrowser/ActionBar.svelte',
])

function svelteFiles(dir: string, prefix = ''): string[] {
  const out: string[] = []
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const rel = prefix ? prefix + '/' + entry.name : entry.name
    const full = join(dir, entry.name)
    if (entry.isDirectory()) {
      out.push(...svelteFiles(full, rel))
      continue
    }
    if (entry.name.endsWith('.svelte')) out.push(rel)
  }
  return out
}

describe('html sinks', () => {
  it('limits {@html} to the reviewed components', () => {
    const root = join(import.meta.dirname, '..')
    const found = svelteFiles(root).filter((rel) =>
      readFileSync(join(root, rel), 'utf8').includes('{@html'),
    )

    expect(found.sort()).toEqual([...allowed].sort())
  })
})
