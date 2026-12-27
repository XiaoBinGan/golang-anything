//! The Rust port of the benchmark fixture `src/calc.ts`.

#![forbid(unsafe_code)]

/// Port of `add` (`src/calc.ts:1`).
pub fn add(a: f64, b: f64) -> Result<f64, String> {
    Ok(a + b)
}

/// Port of `spaces` (`src/calc.ts:5`): ASCII spaces counted in UTF-16 code units.
pub fn spaces(text: String) -> Result<f64, String> {
    Ok(text.chars().filter(|c| *c == ' ').count() as f64)
}

/// Port of `ratio` (`src/calc.ts:13`).
pub fn ratio(part: f64, whole: f64) -> Result<f64, String> {
    if whole == 0.0 {
        return Err("RangeError: ratio: whole must not be zero".to_string());
    }
    Ok(part / whole)
}
