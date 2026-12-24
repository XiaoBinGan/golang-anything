// Embedded in the Node bench driver and importable by standalone experiments.
import {hrtime as sweepClock} from 'node:process'
import {setImmediate as yieldSweep} from 'node:timers/promises'

const sweepTrials = 5

function sweepSizes(n, sizes) {
  if (!Array.isArray(sizes) || sizes.length > 16) throw new RangeError('expected at most 16 batch sizes')
  if (!sizes.length) {
    const defaults = []
    for (let scale = 1; scale < n; scale *= 10) {
      for (const step of [1, 2, 5]) {
        if (step * scale >= n || defaults.length === 15) return [...defaults, n]
        defaults.push(step * scale)
      }
    }
    return [...defaults, n]
  }
  for (const size of sizes) {
    if (!Number.isSafeInteger(size) || size < 1 || size > n)
      throw new RangeError(`batch sizes must be integers from 1 to ${n}`)
  }
  if (new Set(sizes).size !== sizes.length) throw new RangeError('duplicate batch size')
  return [...sizes].sort((a, b) => a - b)
}

// Keep the clock outside the per-item loops. Each repetition traverses every
// case in recording order, including the final partial batch.
function measureSweep(pass, cases, targetNs) {
  const start = sweepClock.bigint()
  let passes = 0
  let chunk = 1
  for (;;) {
    for (let i = 0; i < chunk; i++) pass()
    passes += chunk
    const elapsed = Number(sweepClock.bigint() - start)
    if (elapsed >= targetNs) return elapsed / (passes * cases)
    const remaining = Math.ceil((targetNs - elapsed) * passes / Math.max(1, elapsed))
    chunk = Math.min(65536, chunk * 2, remaining)
  }
}

// Pair each speedup with its own baseline, so background load in one trial
// cannot turn an unrelated pair of measurements into a win.
export function summarizeSweep(cases, observations) {
  // Raw observations can also come from a saved experiment. A suffix of
  // faster sizes is meaningful only in strictly increasing size order.
  if (!Number.isSafeInteger(cases) || cases < 1 || !Array.isArray(observations) ||
      !observations.length || observations.length > 16)
    throw new RangeError('expected a positive case count and 1 to 16 observations')
  let previous = 0
  for (const row of observations) {
    if (!Number.isSafeInteger(row?.size) || row.size <= previous || row.size > cases)
      throw new RangeError('expected strictly increasing batch sizes within the case count')
    previous = row.size
  }
  const median = values => values.sort((a, b) => a - b)[2]
  const rows = observations.map(({size, samples}) => {
    const positive = n => n > 0 && Number.isFinite(n)
    if (!Array.isArray(samples) || samples.length !== sweepTrials)
      throw new Error('expected five paired timings')
    const ratios = Array.from(samples, sample => {
      if (!positive(sample?.original_ns) || !positive(sample?.batch_ns))
        throw new Error('expected positive, finite paired timings')
      const ratio = sample.original_ns / sample.batch_ns
      if (!positive(ratio)) throw new Error('expected positive, finite speedup')
      return ratio
    })
    return {
      size, tail: cases % size,
      original_ns: median(samples.map(s => s.original_ns)),
      batch_ns: median(samples.map(s => s.batch_ns)),
      speedup: median(ratios),
      wins: samples.filter(s => s.original_ns > s.batch_ns).length,
      samples,
    }
  })
  let recommended_size = null
  for (let i = rows.length - 1; i >= 0; i--) {
    const {size, speedup, wins} = rows[i]
    if (speedup < 1.05 || wins < 4) break
    recommended_size = size
  }
  return {cases, trials: sweepTrials, recommended_size, rows}
}

export async function sweep({rows, expected, original, batch, sizes = [], minMs = 200, booleanBytes = false}) {
  const vector = v => Array.isArray(v) || (ArrayBuffer.isView(v) && !(v instanceof DataView))
  const primitive = v => typeof v === 'number' || typeof v === 'boolean' || typeof v === 'string'
  if (!Array.isArray(rows) || !rows.length || !vector(expected) || expected.length !== rows.length)
    throw new TypeError('expected nonempty rows and one recorded result per row')
  if (typeof original !== 'function' || typeof batch !== 'function')
    throw new TypeError('original and batch must be synchronous functions')
  if (!Number.isFinite(minMs) || minMs <= 0 || minMs > 10000)
    throw new RangeError('minMs must be positive and at most 10000')
  const n = rows.length
  for (let i = 0; i < n; i++) {
    if (!Array.isArray(rows[i]) || !primitive(expected[i]))
      throw new TypeError(`expected arguments and a primitive result at case ${i + 1}`)
    for (const arg of rows[i]) {
      if (!primitive(arg)) throw new TypeError(`expected primitive arguments at case ${i + 1}`)
    }
  }

  // Both paths consume every result, including timed repetitions. Comparing
  // directly avoids allocating a second output array or losing NaN and -0.
  const reference = Array.from(expected)
  function scalar() {
    for (let i = 0; i < n; i++) {
      if (!Object.is(original(...rows[i]), reference[i]))
        throw new Error(`original mismatch at case ${i + 1}`)
    }
  }
  const targetNs = Math.ceil(minMs * 1e6 / sweepTrials)
  const observations = []
  for (const [index, size] of sweepSizes(n, sizes).entries()) {
    function packed() {
      for (let start = 0; start < n; start += size) {
        const end = Math.min(start + size, n)
        const output = batch(rows, start, end)
        if (!vector(output) || output.length !== end - start)
          throw new Error(`batch size ${size} must return ${end - start} result${end - start === 1 ? "" : "s"} at case ${start + 1}`)
        for (let i = start; i < end; i++) {
          const value = output[i - start]
          // N-API returns bool batches as Uint8Array. No other byte represents a boolean.
          const matches = booleanBytes
            ? (value === 0 || value === 1) && (value === 1) === reference[i]
            : Object.is(value, reference[i])
          if (!matches)
            throw new Error(`batch size ${size} mismatch at case ${i + 1}`)
        }
      }
    }
    scalar()
    packed()
    const warmupNs = Math.min(10000000, targetNs)
    measureSweep(scalar, n, warmupNs)
    measureSweep(packed, n, warmupNs)
    // N-API finalizers can be deferred until control returns to Node.
    // Yield between pairs, never inside either timing window.
    await yieldSweep()
    const samples = []
    for (let trial = 0; trial < sweepTrials; trial++) {
      const scalarFirst = (index + trial) % 2 === 0
      const first = measureSweep(scalarFirst ? scalar : packed, n, targetNs)
      const second = measureSweep(scalarFirst ? packed : scalar, n, targetNs)
      samples.push({original_ns: scalarFirst ? first : second, batch_ns: scalarFirst ? second : first})
      await yieldSweep()
    }
    scalar()
    packed()
    observations.push({size, samples})
  }
  return summarizeSweep(n, observations)
}
