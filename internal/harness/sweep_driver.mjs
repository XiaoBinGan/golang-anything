// Embedded after CODEC_JS and batch_sweep.mjs by run_bench_js.
import {readFileSync, writeFileSync} from 'node:fs'
import {pathToFileURL} from 'node:url'

const [modulesPath, nativePath, casesPath, outPath, minMs] = process.argv.slice(2)
const config = JSON.parse(readFileSync(modulesPath, 'utf8'))
const {name, item, class: className, arity, sizes, booleanBytes} = config.sweep
const selected = readFileSync(casesPath, 'utf8').split('\n').filter(l => l.trim())
  .map(l => JSON.parse(l)).filter(row => row.fn === name && !Object.hasOwn(row, 'class'))
if (selected.length === 0) throw new Error('No recorded calls for ' + name)
const primitive = value => ['number', 'string', 'boolean'].includes(typeof value)
const rows = [], expected = []
for (const [i, row] of selected.entries()) {
  if (!Array.isArray(row.args) || row.args.length !== arity || !Object.hasOwn(row, 'ok') ||
      Object.hasOwn(row, 'error') || row.stdout || row.args_after || row.kwargs || row.output) {
    throw new Error(name + ' needs successful, fixed-arity, side-effect-free calls. Check case ' + (i + 1))
  }
  const args = row.args.map(dec), result = dec(row.ok)
  if (!args.every(primitive) || !primitive(result)) throw new Error('Sweep requires number, string or boolean inputs and results')
  if (i && args.some((v, j) => j !== item && !Object.is(v, rows[0][j]))) {
    throw new Error('Only the batch parameter may vary. Record fixed values for the other arguments with record --count 0 --inputs')
  }
  rows.push(args)
  expected.push(result)
}
const fixed = rows[0].filter((_, i) => i !== item)
// A CommonJS export may be available only on the default object, as in record.
const mod = await import(pathToFileURL(config.functions[name]).href)
const original = mod[name] ?? mod.default?.[name]
const native = (await import(pathToFileURL(nativePath).href)).default
const Batch = native[className]
if (typeof original !== 'function' || typeof Batch !== 'function') throw new Error('Missing original or built batch export for ' + name)
const batch = (data, start, end) => {
  const values = new Array(end - start)
  for (let i = start; i < end; i++) values[i - start] = data[i][item]
  return new Batch(values).run(...fixed)
}
const result = await sweep({rows, expected, original, batch, sizes, booleanBytes, minMs:Number(minMs)})
writeFileSync(outPath, JSON.stringify(result))
