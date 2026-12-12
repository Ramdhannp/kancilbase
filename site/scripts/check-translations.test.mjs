import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, writeFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, dirname } from 'node:path'
import { analyze, check, navPaths } from './check-translations.mjs'

function site(files) {
  const root = mkdtempSync(join(tmpdir(), 'i18n-'))
  for (const [rel, body] of Object.entries(files)) {
    const p = join(root, rel)
    mkdirSync(dirname(p), { recursive: true })
    writeFileSync(p, body)
  }
  return root
}

const page = (title, h2s, code = 1) =>
  `# ${title}\n\nTeks.\n\n` + h2s.map((h) => `## ${h}\n\nIsi.\n`).join('\n') + '\n```bash\nx\n```\n'.repeat(code)

test('analyze: heading dihitung di luar blok kode dan frontmatter', () => {
  const m = analyze('---\ntitle: x\n---\n# A\n\n## B\n\n```md\n# bukan heading\n## juga bukan\n```\n\n~~~\n## tidak\n~~~\n\n## C\n')
  assert.deepEqual(m.h1, ['A'])
  assert.deepEqual(m.h2, ['B', 'C'])
  assert.equal(m.fences, 2)
})

test('navPaths membaca path dari config', () => {
  assert.deepEqual(navPaths("{ path: 'guide/a', en: 'A' }, { path: 'guide/b' }"), ['guide/a', 'guide/b'])
})

test('lengkap: lulus', () => {
  const root = site({
    'guide/a.md': page('A', ['X', 'Y']),
    'id/guide/a.md': page('A', ['Xi', 'Yi']),
    'README.md': '# dev doc',
    '.vitepress/config.mts': "const g = [{ path: 'guide/a' }]",
  })
  try {
    assert.deepEqual(check(root).problems, [])
  } finally {
    rmSync(root, { recursive: true })
  }
})

test('halaman ID dihapus: gagal', () => {
  const root = site({ 'guide/a.md': page('A', ['X']), 'guide/b.md': page('B', ['X']), 'id/guide/a.md': page('A', ['X']) })
  try {
    const { problems } = check(root)
    assert.equal(problems.length, 1)
    assert.match(problems[0], /Terjemahan ID hilang: id\/guide\/b\.md/)
  } finally {
    rmSync(root, { recursive: true })
  }
})

test('halaman EN hilang: gagal', () => {
  const root = site({ 'id/guide/a.md': page('A', ['X']) })
  try {
    assert.match(check(root).problems[0], /Halaman EN hilang: guide\/a\.md/)
  } finally {
    rmSync(root, { recursive: true })
  }
})

test('jumlah heading level-2 berbeda: gagal dan menyebut kedua daftar', () => {
  const root = site({ 'guide/a.md': page('A', ['X', 'Y', 'Z']), 'id/guide/a.md': page('A', ['X', 'Y']) })
  try {
    const { problems } = check(root)
    assert.equal(problems.length, 1)
    assert.match(problems[0], /level-2 berbeda \(EN 3, ID 2\)/)
    assert.match(problems[0], /X \| Y \| Z/)
  } finally {
    rmSync(root, { recursive: true })
  }
})

test('blok kode berbeda, halaman kosong, dan navigasi yatim: gagal', () => {
  const root = site({
    'guide/a.md': page('A', ['X'], 2),
    'id/guide/a.md': page('A', ['X'], 1),
    'guide/e.md': '',
    'id/guide/e.md': '# E\n',
    'guide/orphan.md': page('O', ['X']),
    'id/guide/orphan.md': page('O', ['X']),
    '.vitepress/config.mts': "[{ path: 'guide/a' }, { path: 'guide/e' }, { path: 'guide/ghost' }]",
  })
  try {
    const all = check(root).problems.join('\n')
    assert.match(all, /guide\/a\.md: jumlah blok kode berbeda/)
    assert.match(all, /guide\/e\.md: halaman kosong di EN/)
    assert.match(all, /Navigasi menunjuk 'guide\/ghost'/)
    assert.match(all, /guide\/orphan\.md: ada berkas tetapi tidak terdaftar/)
  } finally {
    rmSync(root, { recursive: true })
  }
})

test('situs sebenarnya lengkap', () => {
  const real = check(join(dirname(new URL(import.meta.url).pathname), '..'))
  assert.deepEqual(real.problems, [])
  assert.ok(real.pairs >= 30)
})
