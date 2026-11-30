// The node, expand and vite oracle: it reads each file it is given as one
// of three loaders reads it and prints one line of JSON for each, the keys
// the loader set, sorted, each [key, value with no environment, value with
// the sentinel environment] as the hex of its bytes, or why the loader
// refused the file or skipped a line of it.
//
//   NODE_PATH=<node_modules> node oracle.mjs node|expand|vite FILE...
//
// node is dotenv 16.6.1's parse, expand is dotenv-expand 11.0.7 after
// dotenv's config, and vite is Vite 7.3.8's loadEnv of the file as the .env
// of a directory, with every prefix. package.json pins the three; the
// oracle refuses to run with others. CI never runs it: the corpora it writes
// are committed (oracle_test.go).
import { createRequire } from 'node:module'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { pathToFileURL } from 'node:url'
import { fork } from 'node:child_process'

const require = createRequire(import.meta.url)
const nodePath = process.env.NODE_PATH
const pins = { dotenv: '16.6.1', 'dotenv-expand': '11.0.7', vite: '7.3.8' }
for (const [name, version] of Object.entries(pins)) {
  const got = require(`${name}/package.json`).version
  if (got !== version) {
    console.error(`${name} is ${got}, the corpora pin ${version}`)
    process.exit(1)
  }
}
const dotenv = require('dotenv')
const dotenvExpand = require('dotenv-expand')

function clearEnv () {
  for (const k of Object.keys(process.env)) delete process.env[k]
}

let worker = null
let pending = null

// A child reads with Vite: Vite's expandValue replaces references until
// none is left, so a value whose references grow without end runs until
// node runs out of memory. The child has a small heap, and a deadline.
function viteWorker () {
  if (worker === null) {
    const w = fork(new URL(import.meta.url), ['vite-child'], {
      execArgv: ['--max-old-space-size=128'], env: { NODE_PATH: nodePath }, stdio: ['ignore', 'ignore', 'ignore', 'ipc']
    })
    const settle = (err, out) => {
      const p = pending
      pending = null
      if (p === null) return
      clearTimeout(p.timer)
      if (err) p.reject(err)
      else p.resolve(out)
    }
    w.on('message', (m) => m.error === undefined ? settle(null, m.out) : settle(new Error(m.error)))
    w.on('exit', () => { worker = null; settle(new Error('vite does not finish')) })
    w.on('error', () => {})
    worker = w
  }
  return worker
}

function readVite (dir, env) {
  const w = viteWorker()
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => { w.kill('SIGKILL') }, 20000)
    pending = { resolve, reject, timer }
    w.send({ dir, env })
  })
}

async function viteServe () {
  // NODE_PATH, which names the node_modules the pins are installed in, is
  // read for require alone, so Vite's ES module is imported by its path.
  const viteDir = path.dirname(require.resolve('vite/package.json'))
  const { loadEnv } = await import(pathToFileURL(path.join(viteDir, 'dist/node/index.js')).href)
  // A load that throws, as Vite's does for a key such as toString, which
  // it finds on Object.prototype, sends its message back.
  process.on('message', ({ dir, env }) => {
    clearEnv()
    Object.assign(process.env, env)
    try {
      const keys = Object.keys(dotenv.parse(fs.readFileSync(path.join(dir, '.env'))))
      const all = loadEnv('production', dir, '')
      const out = {}
      for (const k of keys) out[k] = all[k]
      process.send({ out })
    } catch (e) {
      process.send({ error: String(e && e.message) || 'refused' })
    }
  })
}

// The names the sentinel environment sets, each the file does not.
const pool = ['A', 'B', 'Z', 'K_1', 'x.y', 'FOO', 'NODE_ENV', 'BROWSER', 'BROWSER_ARGS', 'VITE_USER_NODE_ENV', '1']

// skipped is the first line LINE skips that is not blank or a comment.
// LINE is dotenv's own expression, read from its source.
function skipped (text) {
  const source = fs.readFileSync(path.join(path.dirname(require.resolve('dotenv/package.json')), 'lib/main.js'), 'utf8')
  const LINE = eval(source.match(/^const LINE = (\/.*\/mg)$/m)[1])
  text = text.replace(/\r\n?/mg, '\n')
  const gap = (s) => {
    for (const l of s.split('\n')) {
      if (l.trim() !== '' && !l.trim().startsWith('#')) return `skipped: ${JSON.stringify(l)}`
    }
    return ''
  }
  let from = 0
  let m
  while ((m = LINE.exec(text)) !== null) {
    const g = gap(text.slice(from, m.index))
    if (g) return g
    from = LINE.lastIndex
  }
  return gap(text.slice(from))
}

async function read (mode, file, env, tmp) {
  if (mode === 'node') return dotenv.parse(fs.readFileSync(file))
  if (mode === 'expand') {
    clearEnv()
    Object.assign(process.env, env)
    const out = dotenvExpand.expand(dotenv.config({ path: file, quiet: true }))
    clearEnv()
    if (out.error) throw out.error
    return out.parsed
  }
  const dir = fs.mkdtempSync(path.join(tmp, 'v'))
  fs.copyFileSync(file, path.join(dir, '.env'))
  return readVite(dir, env)
}

function hex (s) {
  return Buffer.from(s, 'utf8').toString('hex')
}

async function main () {
  const mode = process.argv[2]
  if (!['node', 'expand', 'vite'].includes(mode)) {
    console.error('the mode is node, expand or vite')
    process.exit(2)
  }
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'dotenv-oracle-'))
  for (const file of process.argv.slice(3)) {
    const result = {}
    try {
      const s = skipped(fs.readFileSync(file, 'utf8'))
      if (s) throw new Error(s)
      const bare = await read(mode, file, {}, tmp)
      const env = {}
      for (const k of pool) {
        if (!Object.prototype.hasOwnProperty.call(bare, k)) env[k] = `<${k}>`
      }
      let sentinel = {}
      try {
        sentinel = await read(mode, file, env, tmp)
      } catch (e) {}
      const keys = Object.keys(bare).sort()
      if (keys.length > 0) {
        result.entries = keys.map((k) => {
          const e = [hex(k), hex(String(bare[k]))]
          if (Object.prototype.hasOwnProperty.call(sentinel, k)) e.push(hex(String(sentinel[k])))
          return e
        })
      }
    } catch (e) {
      result.refused = String(e && e.message) || 'refused'
    }
    process.stdout.write(JSON.stringify(result) + '\n')
  }
  fs.rmSync(tmp, { recursive: true, force: true })
  if (worker !== null) worker.kill()
}

if (process.argv[2] === 'vite-child') {
  await viteServe()
} else {
  await main()
}
