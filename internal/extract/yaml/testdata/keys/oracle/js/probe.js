// The js-yaml oracle: in node:24, after npm install js-yaml@4, node probe.js
// in a directory holding keys.txt writes js-yaml.jsonl. Each row is a text,
// the type js-yaml loads it as and the property name a plain key of that
// text gets.
const yaml = require('js-yaml')
const fs = require('fs')
console.log(JSON.stringify(['#js-yaml', require('js-yaml/package.json').version]))
for (const t of fs.readFileSync('keys.txt', 'utf8').split('\n')) {
  if (t === '') continue
  let key, type
  try {
    const o = yaml.load(t + ': 0\n')
    const ks = Object.keys(o)
    key = ks.length === 1 ? ks[0] : JSON.stringify(ks)
  } catch (e) { key = 'ERROR ' + (e.reason || String(e.message).split('\n')[0]) }
  try {
    const v = yaml.load(t + '\n')
    type = v === null ? 'null' : (v instanceof Date ? 'date' : typeof v)
  } catch (e) { type = 'ERROR' }
  console.log(JSON.stringify([t, type, key]))
}
