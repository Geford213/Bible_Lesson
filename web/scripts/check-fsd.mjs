#!/usr/bin/env node
import { readdir, readFile, stat } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const sourceRoot = path.join(webRoot, 'src')
const layers = ['app', 'pages', 'widgets', 'features', 'entities', 'shared']
const rank = new Map(layers.map((name, index) => [name, index]))
const sourceExts = ['.ts', '.tsx', '.js', '.jsx', '.mjs']
const resolvableExts = [...sourceExts, '.css']
const indexNames = ['index.ts', 'index.tsx', 'index.js', 'index.jsx']

// Existing root-level files are temporary migration exceptions.
// New application modules must be created inside an FSD layer.
const legacyRootFiles = new Set([
  'api.ts',
  'auth.css', 'catalog.css', 'design-system.css',
  'docx-import.css',
  'styles.css', 'main.tsx', 'miniapp-main.tsx', 'vite-env.d.ts',
])

async function walk(dir) {
  const entries = await readdir(dir, { withFileTypes: true })
  const files = []
  for (const entry of entries) {
    const full = path.join(dir, entry.name)
    if (entry.isDirectory()) files.push(...await walk(full))
    else if (entry.isFile() && sourceExts.includes(path.extname(entry.name))) files.push(full)
  }
  return files
}

async function resolveImport(fromFile, specifier) {
  let base
  if (specifier.startsWith('@/')) base = path.join(sourceRoot, specifier.slice(2))
  else if (specifier.startsWith('.')) base = path.resolve(path.dirname(fromFile), specifier)
  else return null

  const candidates = [base]
  if (!path.extname(base)) {
    for (const ext of resolvableExts) candidates.push(base + ext)
    for (const name of indexNames) candidates.push(path.join(base, name))
  }
  for (const candidate of candidates) {
    try {
      if ((await stat(candidate)).isFile()) return path.resolve(candidate)
    } catch {
      // Continue with the next TypeScript/Vite resolution candidate.
    }
  }
  return null
}

function importsOf(source) {
  const result = new Set()
  const patterns = [
    /\bimport\s*(?:[^'";]*?\sfrom\s*)?['"]([^'"]+)['"]/g,
    /\bexport\s+(?:type\s+)?(?:\*|\{[^}]*\})\s+from\s*['"]([^'"]+)['"]/g,
    /\bimport\(\s*['"]([^'"]+)['"]\s*\)/g,
  ]
  for (const pattern of patterns) {
    for (const match of source.matchAll(pattern)) result.add(match[1])
  }
  return [...result]
}

const partsOf = file => path.relative(sourceRoot, file).split(path.sep)
const layerOf = file => partsOf(file).length > 1 ? partsOf(file)[0] : null
const sliceOf = (file, layer) => layer === 'shared' ? 'shared' : (partsOf(file)[1] ?? '')

function appContextOf(file) {
  const parts = partsOf(file)
  const layer = parts[0]
  const slice = parts[1] ?? ''
  if (layer === 'app') return slice === 'miniapp' ? 'miniapp' : slice === 'admin' ? 'admin' : null
  if (layer === 'pages') return slice === 'miniapp' ? 'miniapp' : 'admin'
  if (layer === 'widgets' || layer === 'features') {
    return slice.startsWith('miniapp-') ? 'miniapp' : 'admin'
  }
  return null
}

function isPublicApi(file, layer) {
  const parts = partsOf(file)
  const sliceRoot = path.join(sourceRoot, layer, parts[1] ?? '')
  return path.dirname(file) === sliceRoot && indexNames.includes(path.basename(file))
}

async function main() {
  let files
  try {
    files = await walk(sourceRoot)
  } catch (error) {
    console.error('FSD check failed: cannot read source directory: ' + error.message)
    process.exitCode = 1
    return
  }

  const errors = []
  let checked = 0
  let legacy = 0
  let legacyImports = 0

  for (const file of files) {
    const parts = partsOf(file)
    if (parts.length === 1) {
      if (legacyRootFiles.has(parts[0])) legacy++
      else errors.push(path.relative(webRoot, file) + ': source file is outside an FSD layer')
      continue
    }

    const layer = parts[0]
    if (!rank.has(layer)) {
      errors.push(path.relative(webRoot, file) + ': unknown layer "' + layer + '"')
      continue
    }
    if (parts.length < 3) {
      errors.push(path.relative(webRoot, file) + ': put source inside a slice/segment directory, not directly in ' + layer)
      continue
    }

    checked++
    const content = await readFile(file, 'utf8')
    for (const specifier of importsOf(content)) {
      const target = await resolveImport(file, specifier)
      if (!target) continue
      const targetLayer = layerOf(target)
      if (!targetLayer) {
        if (partsOf(target).length === 1) legacyImports++
        continue
      }
      if (!rank.has(targetLayer)) {
        errors.push(path.relative(webRoot, file) + ': import from unknown layer "' + targetLayer + '" (' + specifier + ')')
        continue
      }
      if (partsOf(target).length < 3) {
        errors.push(path.relative(webRoot, file) + ': imported module is not inside a slice/segment (' + specifier + ')')
        continue
      }
      if (rank.get(targetLayer) < rank.get(layer)) {
        errors.push(path.relative(webRoot, file) + ': ' + layer + ' must not depend on upper layer ' + targetLayer + ' (' + specifier + ')')
        continue
      }

      const sourceContext = appContextOf(file)
      const targetContext = appContextOf(target)
      if (sourceContext && targetContext && sourceContext !== targetContext) {
        errors.push(path.relative(webRoot, file) + ': ' + sourceContext + ' app must not depend on ' + targetContext + ' app slice (' + specifier + ')')
        continue
      }

      const sameSlice = layer === targetLayer && sliceOf(file, layer) === sliceOf(target, targetLayer)
      if (layer === 'app' && targetLayer === 'app' && !sameSlice) {
        errors.push(path.relative(webRoot, file) + ': Admin and Mini App app layers must remain independent (' + specifier + ')')
        continue
      }
      if (!sameSlice && targetLayer !== 'shared' && !isPublicApi(target, targetLayer)) {
        errors.push(path.relative(webRoot, file) + ': cross-slice import must use ' + targetLayer + '/' + sliceOf(target, targetLayer) + '/index.ts (' + specifier + ')')
      }
    }
  }

  if (errors.length) {
    console.error('FSD boundary check failed with ' + errors.length + ' violation(s):')
    for (const error of errors) console.error('- ' + error)
    process.exitCode = 1
    return
  }

  console.log('FSD boundary check passed: ' + checked + ' layered source file(s) checked.')
  console.log('Temporary legacy root files allowed: ' + legacy + '; imports into legacy root files: ' + legacyImports + '.')
  if (checked === 0) console.log('No FSD slices migrated yet; existing root-level files remain temporarily allowed.')
}

await main()
