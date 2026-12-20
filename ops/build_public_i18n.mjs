#!/usr/bin/env node
// Build assets/public-i18n.js from the dictionary JSON + runtime template.
//   node ops/build_public_i18n.mjs          write the asset
//   node ops/build_public_i18n.mjs --check  exit 1 when the committed asset is stale
import { readFileSync, writeFileSync, existsSync } from 'node:fs'
import { dirname, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const dictPath = resolve(root, 'frontend/src/i18n/public-en.json')
const runtimePath = resolve(root, 'ops/public_i18n_runtime.js')
const outPath = resolve(root, 'assets/public-i18n.js')

const dict = JSON.parse(readFileSync(dictPath, 'utf8'))
const runtime = readFileSync(runtimePath, 'utf8')
// The runtime is embedded verbatim inside the output header comment-free so
// static pages can load a single small script with no build step at deploy time.
const built = runtime.replace('__DWZ_PUBLIC_DICT__', JSON.stringify(dict))

const check = process.argv.includes('--check')
if (check) {
  const current = existsSync(outPath) ? readFileSync(outPath, 'utf8') : ''
  if (current !== built) {
    console.error('assets/public-i18n.js is stale; run: node ops/build_public_i18n.mjs')
    process.exit(1)
  }
  console.log(`public-i18n.js up to date (${Object.keys(dict).length} entries)`)
} else {
  writeFileSync(outPath, built)
  console.log(`wrote assets/public-i18n.js (${Object.keys(dict).length} entries, ${built.length} bytes)`)
}
