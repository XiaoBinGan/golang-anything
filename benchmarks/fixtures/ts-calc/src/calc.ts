export function add(a: number, b: number): number {
  return a + b
}

export function spaces(text: string): number {
  let n = 0
  for (let i = 0; i < text.length; i++) {
    if (text[i] === ' ') n++
  }
  return n
}

export function ratio(part: number, whole: number): number {
  if (whole === 0) throw new RangeError('ratio: whole must not be zero')
  return part / whole
}
