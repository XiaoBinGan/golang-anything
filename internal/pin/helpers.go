package pin

// JS is installed at the top of the Node record and diff scripts. When
// RUST_ANYTHING_NOW_MS is set it fixes Date and seeds Math.random with
// mulberry32; pinCase(index) restarts the generator before each case and
// records the case number in RUST_ANYTHING_CASE. Without the variable it only
// exposes a no-op pinCase, so an unpinned run keeps Node's real clock and PRNG.
const JS = `const pinCase = (() => {
  const now = process.env.RUST_ANYTHING_NOW_MS
  if (now === undefined) return () => {}
  const nowMs = Number(now)
  const seed = Number(process.env.RUST_ANYTHING_SEED ?? 0) >>> 0
  let state = seed
  const RealDate = Date
  class PinnedDate extends RealDate {
    constructor(...args) { super(...(args.length === 0 ? [nowMs] : args)) }
    static now() { return nowMs }
    static [Symbol.hasInstance](v) { return v instanceof RealDate }
  }
  globalThis.Date = new Proxy(PinnedDate, { apply: () => new RealDate(nowMs).toString() })
  Math.random = () => {
    state = (state + 0x6D2B79F5) >>> 0
    let t = state
    t = Math.imul(t ^ (t >>> 15), t | 1)
    t ^= t + Math.imul(t ^ (t >>> 7), t | 61)
    return ((t ^ (t >>> 14)) >>> 0) / 4294967296
  }
  return (index) => {
    state = seed
    process.env.RUST_ANYTHING_CASE = String(index)
  }
})()
`

// Python is installed at the top of the Python record and diff scripts. It
// fixes time.time, datetime.now/utcnow/today and date.today, replaces the
// random module's draws with mulberry32, and defines PIN_CASE(index), called
// before each case, to restart the stream and update RUST_ANYTHING_CASE.
// Without RUST_ANYTHING_NOW_MS, pin_clock leaves the real clock and PRNG alone
// and PIN_CASE stays nil. Calling pin_clock at the end installs it on import,
// before the generated driver imports the unit under test.
const Python = `import os
import time

PIN_CASE = None


def pin_clock():
    """With RUST_ANYTHING_NOW_MS set: a fixed clock and mulberry32 behind random, restarted
    from RUST_ANYTHING_SEED by PIN_CASE before each case (see rust-anything's pinned.rs)."""
    global PIN_CASE
    now = os.environ.get("RUST_ANYTHING_NOW_MS")
    if now is None:
        return
    import datetime as dt
    import random as rnd
    now_ms = int(now)
    seconds = now_ms / 1000
    seed = int(os.environ.get("RUST_ANYTHING_SEED", "0")) & 0xFFFFFFFF
    time.time = lambda: seconds
    time.time_ns = lambda: now_ms * 1_000_000
    base_datetime, base_date = dt.datetime, dt.date

    def pinned_type(base, methods):
        class Meta(type):
            def __instancecheck__(cls, obj):
                return isinstance(obj, base)

            def __subclasscheck__(cls, sub):
                return issubclass(sub, base)

        pinned = Meta(base.__name__, (base,), {k: classmethod(f) for k, f in methods.items()})
        pinned.__module__ = base.__module__
        return pinned

    dt.datetime = pinned_type(base_datetime, {
        "now": lambda cls, tz=None: base_datetime.fromtimestamp(seconds, tz),
        "utcnow": lambda cls: base_datetime.fromtimestamp(seconds, dt.timezone.utc).replace(tzinfo=None),
        "today": lambda cls: base_datetime.fromtimestamp(seconds),
    })
    dt.date = pinned_type(base_date, {"today": lambda cls: base_date.fromtimestamp(seconds)})
    state = [seed]

    def next_u32():
        s = (state[0] + 0x6D2B79F5) & 0xFFFFFFFF
        state[0] = s
        t = ((s ^ (s >> 15)) * (s | 1)) & 0xFFFFFFFF
        t ^= (t + ((t ^ (t >> 7)) * (t | 61))) & 0xFFFFFFFF
        return t ^ (t >> 14)

    class Pinned(rnd.Random):
        def seed(self, *args, **kwargs):
            self.gauss_next = None

        def random(self):
            return next_u32() / 4294967296

        def getrandbits(self, k):
            if k < 0:
                raise ValueError("number of bits must be non-negative")
            out, shift = 0, 0
            while k > 0:
                r = next_u32()
                if k < 32:
                    r >>= 32 - k
                out |= r << shift
                shift += 32
                k -= 32
            return out

    inst = Pinned()
    for name in rnd.__all__:
        if not isinstance(getattr(rnd, name, None), type) and callable(getattr(inst, name, None)):
            setattr(rnd, name, getattr(inst, name))

    def pin_case(index):
        state[0] = seed
        inst.gauss_next = None
        os.environ["RUST_ANYTHING_CASE"] = str(index)

    PIN_CASE = pin_case


pin_clock()
`

// InjectJS prepends the JS helper to a generated Node driver. The helper reads
// the pinned environment at load time, before the driver imports the unit.
func InjectJS(source string) string { return JS + source }

// InjectPython prepends the Python helper to a generated driver. The helper
// installs the pinned clock, PRNG and PIN_CASE at load time, before the driver
// imports the unit.
func InjectPython(source string) string { return Python + "\n" + source }
