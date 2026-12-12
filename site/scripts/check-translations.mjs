#!/usr/bin/env node
// Pemeriksa kelengkapan terjemahan EN ↔ ID (P3-F4).
//
// Aturan (semuanya membuat exit code 1):
//   1. Setiap halaman EN (site/**.md di luar id/) punya pasangan di site/id/ dengan path yang sama, dan
//      sebaliknya.
//   2. Pasangan punya jumlah heading level-1 dan level-2 yang sama (di luar blok kode dan frontmatter),
//      sehingga bagian yang belum diterjemahkan atau tertinggal ketahuan.
//   3. Pasangan punya jumlah blok kode berpagar yang sama (contoh kode tidak diterjemahkan, jadi harus ada
//      di kedua versi) dan keduanya tidak kosong.
//   4. Daftar halaman di navigasi (.vitepress/config.mts) cocok dengan berkas yang ada: setiap halaman
//      terdaftar ada di kedua bahasa dan setiap halaman berkas terdaftar di navigasi.
//
// Pemakaian: node scripts/check-translations.mjs [akar-situs]   (bawaan: folder induk skrip ini)
import { readdirSync, readFileSync, statSync, existsSync } from 'node:fs'
import { join, relative, sep, dirname } from 'node:path'
import { fileURLToPath } from 'node:url'

// Berkas yang bukan halaman situs (dokumentasi pengembang folder site/ sendiri).
const NOT_PAGES = new Set(['README.md'])
const SKIP_DIRS = new Set(['node_modules', '.vitepress', 'scripts', 'public', 'dist'])

export function listPages(root) {
  const out = []
  const walk = (dir) => {
    for (const name of readdirSync(dir)) {
      const full = join(dir, name)
      if (statSync(full).isDirectory()) {
        if (!SKIP_DIRS.has(name)) walk(full)
      } else if (name.endsWith('.md')) {
        const rel = relative(root, full).split(sep).join('/')
        if (!NOT_PAGES.has(rel)) out.push(rel)
      }
    }
  }
  walk(root)
  return out.sort()
}

// Metrik struktur satu halaman: heading h1/h2 (di luar blok kode dan frontmatter) dan jumlah blok kode.
export function analyze(src) {
  let text = src.replace(/\r\n/g, '\n')
  let front = ''
  if (text.startsWith('---\n')) {
    const end = text.indexOf('\n---', 4)
    if (end !== -1) {
      front = text.slice(4, end)
      text = text.slice(end + 4)
    }
  }
  // Beranda (layout: home) hanya berisi frontmatter: bandingkan jumlah tombol dan kartu fiturnya.
  const actions = (front.match(/^\s*- theme:/gm) ?? []).length
  const features = (front.match(/^\s*- title:/gm) ?? []).length
  const h1 = []
  const h2 = []
  let fences = 0
  let fence = null
  for (const line of text.split('\n')) {
    const m = line.match(/^ {0,3}(`{3,}|~{3,})/)
    if (m) {
      if (!fence) {
        fence = m[1][0].repeat(m[1].length)
        fences++
      } else if (line.trim().startsWith(fence[0].repeat(fence.length)) && /^ {0,3}[`~]+\s*$/.test(line)) {
        fence = null
      }
      continue
    }
    if (fence) continue
    let h
    if ((h = line.match(/^# (.+?)\s*#*\s*$/))) h1.push(h[1])
    else if ((h = line.match(/^## (.+?)\s*#*\s*$/))) h2.push(h[1])
  }
  return { h1, h2, fences, actions, features, empty: text.trim() === '' && front.trim() === '' }
}

// Path halaman yang terdaftar di navigasi (.vitepress/config.mts): path: 'guide/quickstart'.
export function navPaths(configSrc) {
  return [...configSrc.matchAll(/\bpath:\s*'([^']+)'/g)].map((m) => m[1])
}

export function check(root) {
  const problems = []
  const pages = listPages(root)
  const en = pages.filter((p) => !p.startsWith('id/'))
  const id = pages.filter((p) => p.startsWith('id/')).map((p) => p.slice(3))
  const enSet = new Set(en)
  const idSet = new Set(id)

  for (const p of en) if (!idSet.has(p)) problems.push(`Terjemahan ID hilang: id/${p} (pasangan dari ${p})`)
  for (const p of id) if (!enSet.has(p)) problems.push(`Halaman EN hilang: ${p} (pasangan dari id/${p})`)

  for (const p of en.filter((p) => idSet.has(p))) {
    const a = analyze(readFileSync(join(root, p), 'utf8'))
    const b = analyze(readFileSync(join(root, 'id', p), 'utf8'))
    if (a.empty || b.empty) {
      problems.push(`${p}: halaman kosong di ${a.empty ? 'EN' : 'ID'}`)
      continue
    }
    if (a.h1.length !== b.h1.length) {
      problems.push(`${p}: jumlah heading level-1 berbeda (EN ${a.h1.length}, ID ${b.h1.length})`)
    }
    if (a.h2.length !== b.h2.length) {
      problems.push(
        `${p}: jumlah heading level-2 berbeda (EN ${a.h2.length}, ID ${b.h2.length})\n` +
          `    EN: ${a.h2.join(' | ')}\n    ID: ${b.h2.join(' | ')}`,
      )
    }
    if (a.actions !== b.actions || a.features !== b.features) {
      problems.push(
        `${p}: tombol/kartu beranda berbeda (EN ${a.actions}/${a.features}, ID ${b.actions}/${b.features})`,
      )
    }
    if (a.fences !== b.fences) {
      problems.push(`${p}: jumlah blok kode berbeda (EN ${a.fences}, ID ${b.fences})`)
    }
  }

  const cfgPath = join(root, '.vitepress', 'config.mts')
  if (existsSync(cfgPath)) {
    const nav = new Set(navPaths(readFileSync(cfgPath, 'utf8')))
    for (const n of nav) {
      for (const [lang, set] of [['EN', enSet], ['ID', idSet]]) {
        if (!set.has(`${n}.md`)) problems.push(`Navigasi menunjuk '${n}' tetapi halaman ${lang}-nya tidak ada`)
      }
    }
    for (const p of en) {
      if (p === 'index.md') continue
      if (!nav.has(p.replace(/\.md$/, ''))) problems.push(`${p}: ada berkas tetapi tidak terdaftar di navigasi (.vitepress/config.mts)`)
    }
  }
  return { problems, pairs: en.filter((p) => idSet.has(p)).length, en: en.length, id: id.length }
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  const root = process.argv[2] ?? join(dirname(fileURLToPath(import.meta.url)), '..')
  const r = check(root)
  if (r.problems.length) {
    console.error(`Terjemahan EN ↔ ID tidak lengkap (${r.problems.length} masalah):\n`)
    for (const p of r.problems) console.error(`  ✖ ${p}`)
    process.exit(1)
  }
  console.log(`Terjemahan lengkap: ${r.pairs} pasang halaman EN ↔ ID (${r.en} EN, ${r.id} ID).`)
}
