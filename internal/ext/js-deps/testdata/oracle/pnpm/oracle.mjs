// The pnpm oracle: it reads each file it is given as a pnpm workspace,
// its pnpm-workspace.yaml and, after a line @@@@, a package's package.json,
// and prints one line of JSON for each: the range each catalog gives each
// package, ["catalog", catalog, package, range], and what each catalog:
// range of the package.json resolves to, ["ref", package, catalog, range]
// or ["ref", package, "misconfiguration"], sorted; or why pnpm refused the
// workspace file.
//
//   NODE_PATH=<node_modules> node oracle.mjs FILE...
//
// It runs pnpm 10's own code: readWorkspaceManifest, which reads and checks
// the file, getCatalogsFromWorkspaceManifest and resolveFromCatalog, the
// releases package.json pins and pnpm 10.26.0 bundles. CI never runs it:
// the corpus it writes is committed (oracle_test.go).
import { createRequire } from 'node:module'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'

const require = createRequire(import.meta.url)
const pins = { '@pnpm/workspace.read-manifest': '1000.3.2', '@pnpm/catalogs.config': '1000.0.6', '@pnpm/catalogs.resolver': '1000.0.5' }
for (const [name, version] of Object.entries(pins)) {
  const got = JSON.parse(fs.readFileSync(path.join(process.env.NODE_PATH, name, 'package.json'), 'utf8')).version
  if (got !== version) {
    console.error(`${name} is ${got}, the corpus pins ${version}`)
    process.exit(1)
  }
}
const { readWorkspaceManifest } = require('@pnpm/workspace.read-manifest')
const { getCatalogsFromWorkspaceManifest } = require('@pnpm/catalogs.config')
const { resolveFromCatalog } = require('@pnpm/catalogs.resolver')
const sections = ['dependencies', 'devDependencies', 'peerDependencies', 'optionalDependencies']

async function read (file) {
  const [ws, pkg] = fs.readFileSync(file, 'utf8').split('\n@@@@\n')
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'ws-'))
  fs.writeFileSync(path.join(dir, 'pnpm-workspace.yaml'), ws)
  let catalogs
  try {
    catalogs = getCatalogsFromWorkspaceManifest(await readWorkspaceManifest(dir))
  } catch (e) {
    return { refused: e.code ?? String(e.message) }
  }
  const entries = []
  for (const [name, catalog] of Object.entries(catalogs)) {
    for (const [pkgName, range] of Object.entries(catalog ?? {})) entries.push(['catalog', name, pkgName, range])
  }
  const manifest = JSON.parse(pkg)
  for (const section of sections) {
    for (const [alias, bareSpecifier] of Object.entries(manifest[section] ?? {})) {
      const r = resolveFromCatalog(catalogs, { alias, bareSpecifier })
      if (r.type === 'found') entries.push(['ref', alias, r.resolution.catalogName, r.resolution.specifier])
      if (r.type === 'misconfiguration') entries.push(['ref', alias, 'misconfiguration'])
    }
  }
  entries.sort((a, b) => JSON.stringify(a) < JSON.stringify(b) ? -1 : 1)
  return { entries }
}

for (const file of process.argv.slice(2)) console.log(JSON.stringify(await read(file)))
