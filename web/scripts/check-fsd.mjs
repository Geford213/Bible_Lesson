#!/usr/bin/env node
import { readdir, readFile, stat } from 'node:fs/promises'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const webRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const sourceRoot = path.join(webRoot, 'src')
const layers = ['app', 'pages', 'widgets', 'features', 'entities', 'shared']
const rank = new Map(layers.map((name, index) => [name, index]))
const sourceExts = ['.ts', '.tsx', '.js', '.jsx', '.mjs', '.css']
const indexNames = ['index.ts', 'index.tsx', 'index.js', 'index.jsx']
const appEntrypoints = [
  path.join(sourceRoot, 'app', 'admin', 'main.tsx'),
  path.join(sourceRoot, 'app', 'miniapp', 'main.tsx'),
]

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
    for (const ext of sourceExts) candidates.push(base + ext)
    for (const name of indexNames) candidates.push(path.join(base, name))
  }
  for (const candidate of candidates) {
    try {
      if ((await stat(candidate)).isFile()) return path.resolve(candidate)
    } catch {
      // Continue with the next TypeScript, JavaScript, or CSS resolution candidate.
    }
  }
  return null
}

function importsOf(source, file) {
  const result = new Set()
  const patterns = [
    /\bimport\s*(?:[^'";]*?\sfrom\s*)?['"]([^'"]+)['"]/g,
    /\bexport\s+(?:type\s+)?(?:\*|\{[^}]*\})\s+from\s*['"]([^'"]+)['"]/g,
    /\bimport\(\s*['"]([^'"]+)['"]\s*\)/g,
  ]
  for (const pattern of patterns) {
    for (const match of source.matchAll(pattern)) result.add(match[1])
  }

  if (path.extname(file) === '.css') {
    for (const match of source.matchAll(/@import\s+(?:url\(\s*)?['"]([^'"]+)['"]\s*\)?/g)) {
      result.add(match[1])
    }
  }
  return [...result]
}

const partsOf = file => path.relative(sourceRoot, file).split(path.sep)
const layerOf = file => partsOf(file)[0]
const sliceOf = file => partsOf(file)[1] ?? ''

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
  if (layer === 'shared') return indexNames.includes(path.basename(file))
  const parts = partsOf(file)
  const sliceRoot = path.join(sourceRoot, layer, parts[1] ?? '')
  return path.dirname(file) === sliceRoot && indexNames.includes(path.basename(file))
}

function relativePath(file) {
  return path.relative(webRoot, file).split(path.sep).join('/')
}

function collectCycles(files, graph) {
  const state = new Map()
  const stack = []
  const reported = new Set()
  const cycles = []

  function visit(file) {
    state.set(file, 1)
    stack.push(file)
    for (const dependency of graph.get(file) ?? []) {
      if (!graph.has(dependency)) continue
      const dependencyState = state.get(dependency) ?? 0
      if (dependencyState === 1) {
        const start = stack.indexOf(dependency)
        const cycle = [...stack.slice(start), dependency]
        const signature = cycle.slice(0, -1).map(relativePath).sort().join('|')
        if (!reported.has(signature)) {
          reported.add(signature)
          cycles.push(cycle.map(relativePath).join(' -> '))
        }
      } else if (dependencyState === 0) {
        visit(dependency)
      }
    }
    stack.pop()
    state.set(file, 2)
  }

  for (const file of files) {
    if ((state.get(file) ?? 0) === 0) visit(file)
  }
  return cycles
}

function collectReachable(entrypoints, graph, errors) {
  const reachable = new Set()
  const visit = file => {
    if (reachable.has(file)) return
    reachable.add(file)
    for (const dependency of graph.get(file) ?? []) visit(dependency)
  }

  for (const entrypoint of entrypoints) {
    if (!graph.has(entrypoint)) {
      errors.push(relativePath(entrypoint) + ': configured application entrypoint does not exist')
      continue
    }
    visit(entrypoint)
  }
  return reachable
}

async function main() {
  let files
  try {
    files = (await walk(sourceRoot)).map(file => path.resolve(file))
  } catch (error) {
    console.error('FSD check failed: cannot read source directory: ' + error.message)
    process.exitCode = 1
    return
  }

  const errors = []
  const graph = new Map(files.map(file => [file, new Set()]))
  let checked = 0

  for (const file of files) {
    const parts = partsOf(file)
    if (parts.length === 1) {
      errors.push(relativePath(file) + ': source file is outside an FSD layer')
      continue
    }

    const layer = parts[0]
    if (!rank.has(layer)) {
      errors.push(relativePath(file) + ': unknown layer "' + layer + '"')
      continue
    }
    if (parts.length < 3) {
      errors.push(relativePath(file) + ': put source inside a slice/segment directory, not directly in ' + layer)
      continue
    }

    checked++
    const content = await readFile(file, 'utf8')
    for (const specifier of importsOf(content, file)) {
      const isLocalImport = specifier.startsWith('@/') || specifier.startsWith('.')
      if (!isLocalImport) continue

      const target = await resolveImport(file, specifier)
      if (!target) {
        errors.push(relativePath(file) + ': cannot resolve local import "' + specifier + '"')
        continue
      }
      graph.get(file).add(target)

      const targetParts = partsOf(target)
      if (targetParts.length === 1) {
        errors.push(relativePath(file) + ': import points outside an FSD layer (' + specifier + ')')
        continue
      }

      const targetLayer = layerOf(target)
      if (!rank.has(targetLayer)) {
        errors.push(relativePath(file) + ': import from unknown layer "' + targetLayer + '" (' + specifier + ')')
        continue
      }
      if (targetParts.length < 3) {
        errors.push(relativePath(file) + ': imported module is not inside a slice/segment (' + specifier + ')')
        continue
      }
      if (rank.get(targetLayer) < rank.get(layer)) {
        errors.push(relativePath(file) + ': ' + layer + ' must not depend on upper layer ' + targetLayer + ' (' + specifier + ')')
        continue
      }

      const sourceContext = appContextOf(file)
      const targetContext = appContextOf(target)
      if (sourceContext && targetContext && sourceContext !== targetContext) {
        errors.push(relativePath(file) + ': ' + sourceContext + ' app must not depend on ' + targetContext + ' app slice (' + specifier + ')')
        continue
      }

      const sameSlice = layer === targetLayer && sliceOf(file) === sliceOf(target)
      if (!sameSlice && !isPublicApi(target, targetLayer)) {
        errors.push(relativePath(file) + ': cross-slice import must use ' + targetLayer + '/' + sliceOf(target) + '/index.ts (' + specifier + ')')
      }
    }
  }

  for (const cycle of collectCycles(files, graph)) {
    errors.push('cyclic dependency detected: ' + cycle)
  }

  const reachable = collectReachable(appEntrypoints, graph, errors)
  for (const file of files) {
    if (file.endsWith('.d.ts')) continue
    if (!reachable.has(file)) {
      errors.push(relativePath(file) + ': source file is not reachable from either HTML application entrypoint')
    }
  }

  if (errors.length) {
    console.error('FSD audit failed with ' + errors.length + ' violation(s):')
    for (const error of errors) console.error('- ' + error)
    process.exitCode = 1
    return
  }

  console.log('FSD audit passed: ' + checked + ' source and stylesheet file(s) checked.')
  console.log('Verified: layer direction, public slice APIs, Admin/Mini App isolation, local import resolution, dependency cycles, and entrypoint reachability.')
}

await main()
