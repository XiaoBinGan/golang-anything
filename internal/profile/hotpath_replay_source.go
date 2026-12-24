package profile

// hotpathReplayDecode is upstream's profile_hotpath_decode.rs.in. The generated replay includes it
// before main so recorded arguments are decoded with the same Python markers as the bridge.
const hotpathReplayDecode = `fn arg<T: serde::de::DeserializeOwned>(args: &[serde_json::Value], i: usize) -> Option<T> {
    decode_arg(args, i, RA_PYTHON_INPUTS)
}

// Match pyconv::arg: a custom type receives a single, recursively
// unescaped JSON value, even if ordinary Serde decoding would succeed.
fn python_custom_arg<T: serde::de::DeserializeOwned>(
    args: &[serde_json::Value],
    i: usize,
) -> Option<T> {
    let Some(mut value) = args.get(i).cloned() else {
        return arg(args, i);
    };
    // Python passes None for an omitted positional slot. Check the original
    // marker before unescaping a literal dictionary with the same key.
    if value
        .as_object()
        .is_some_and(|o| o.len() == 1 && o.contains_key("$undefined"))
    {
        value = serde_json::Value::Null;
    } else {
        normalize_python_value(&mut value, true);
    }
    serde_json::from_value(value).ok()
}

fn decode_arg<T: serde::de::DeserializeOwned>(
    args: &[serde_json::Value],
    i: usize,
    python: bool,
) -> Option<T> {
    use serde::de::IntoDeserializer;
    type E = serde::de::value::Error;
    let Some(v) = args.get(i) else {
        return <T as serde::Deserialize>::deserialize(
            IntoDeserializer::<E>::into_deserializer(()),
        )
        .ok();
    };
    // Value and containers of Value accept any JSON, so waiting for
    // deserialization to fail would let a Python float reach the port as a map.
    let mut decoded = v.clone();
    if python {
        normalize_python_value(&mut decoded, false);
    }
    let v = &decoded;
    // Direct Python maps unwrap the dictionary itself, while Value entries
    // keep their own escapes. A raw JSON decode could silently skip that.
    let result = if python {
        <T as serde::Deserialize>::deserialize(python_replay::Input(v))
    } else {
        <T as serde::Deserialize>::deserialize(v)
    };
    if let Ok(t) = result {
        return Some(t);
    }
    if let Some(n) = v.get("$num").and_then(|n| n.as_str()) {
        let x = match n {
            "NaN" => f64::NAN,
            "Infinity" => f64::INFINITY,
            "-Infinity" => f64::NEG_INFINITY,
            "-0" => -0.0,
            _ => return None,
        };
        return <T as serde::Deserialize>::deserialize(IntoDeserializer::<E>::into_deserializer(x))
            .ok();
    }
    if v.get("$undefined").is_some() {
        return <T as serde::Deserialize>::deserialize(
            IntoDeserializer::<E>::into_deserializer(()),
        )
        .ok();
    }
    if let Some(text) = v.as_str() {
        let bytes: Vec<serde_json::Value> = text.bytes().map(serde_json::Value::from).collect();
        if let Ok(t) = serde_json::from_value(serde_json::Value::Array(bytes)) {
            return Some(t);
        }
    }
    if python {
        // A failed typed decode must stay undecoded: plain() would also
        // strip markers from siblings whose target type is Value.
        return None;
    }
    serde_json::from_value(plain(v)).ok()
}

fn normalize_python_value(value: &mut serde_json::Value, unescape: bool) {
    use serde_json::Value;
    let normalize = |child: &mut Value| normalize_python_value(child, unescape);
    match value {
        Value::Array(items) => items.iter_mut().for_each(normalize),
        Value::Object(map) => {
            if map.len() == 1 {
                // The escaped dictionary itself is literal. Its values may be markers.
                if let Some(Value::Object(entries)) = map.get_mut("$object") {
                    entries.values_mut().for_each(normalize);
                    if unescape {
                        // Remove exactly one wrapper. Its contents may themselves
                        // be a literal dict with a single marker-shaped key.
                        let literal = std::mem::take(entries);
                        *map = literal;
                    }
                    return;
                }
                // The recorder marks integers beyond 2^53. The live Value
                // binding uses numbers for every integer that fits in i64.
                if let Some(n) = map
                    .get("$int")
                    .and_then(Value::as_str)
                    .and_then(|n| n.parse::<i64>().ok())
                {
                    *value = n.into();
                    return;
                }
                if let Some(num) = map
                    .get("$float")
                    .and_then(Value::as_str)
                    .and_then(|n| n.parse::<f64>().ok())
                    .and_then(serde_json::Number::from_f64)
                {
                    *value = Value::Number(num);
                    return;
                }
            }
            map.values_mut().for_each(normalize);
        }
        _ => {}
    }
}

// The Python binding converts each tuple element using its own target
// type. Serde requests deserialize_any for Value, and deserialize_tuple
// or deserialize_seq for typed tuples and vectors. Only the latter two
// should see the contents of a tuple marker as a sequence.
mod python_replay {
    use serde::Deserializer;
    use serde::de::value::{MapDeserializer, SeqDeserializer};
    use serde::de::{IntoDeserializer, Visitor};
    use serde_json::{Error, Value};

    pub(super) struct Input<'a>(pub(super) &'a Value);

    impl<'de> IntoDeserializer<'de, Error> for Input<'de> {
        type Deserializer = Self;

        fn into_deserializer(self) -> Self {
            self
        }
    }

    impl<'de> Input<'de> {
        fn marker(&self, key: &str) -> Option<&'de Value> {
            self.0.as_object().filter(|map| map.len() == 1)?.get(key)
        }
    }

    impl<'de> Deserializer<'de> for Input<'de> {
        type Error = Error;

        fn deserialize_any<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
            self.0.deserialize_any(visitor)
        }

        fn deserialize_seq<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
            let Some(items) = self.marker("$tuple").unwrap_or(self.0).as_array() else {
                return Err(serde::de::Error::custom("expected Python list or tuple"));
            };
            SeqDeserializer::new(items.iter().map(Input)).deserialize_any(visitor)
        }

        fn deserialize_tuple<V: Visitor<'de>>(
            self,
            _: usize,
            visitor: V,
        ) -> Result<V::Value, Error> {
            if self.marker("$tuple").is_none() {
                return Err(serde::de::Error::custom("expected Python tuple"));
            }
            self.deserialize_seq(visitor)
        }

        fn deserialize_option<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
            if self.0.is_null() {
                visitor.visit_none()
            } else {
                visitor.visit_some(self)
            }
        }

        fn deserialize_map<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
            let Some(map) = self.marker("$object").unwrap_or(self.0).as_object() else {
                return Err(serde::de::Error::custom("expected Python dictionary"));
            };
            if self.marker("$tuple").is_some() {
                return Err(serde::de::Error::custom("tuple is not a dictionary"));
            }
            let entries = map.iter().map(|(k, v)| (k.as_str(), Input(v)));
            MapDeserializer::new(entries).deserialize_any(visitor)
        }

        fn deserialize_f64<V: Visitor<'de>>(self, visitor: V) -> Result<V::Value, Error> {
            // PyO3 accepts large Python integers as f64, but a Value slot
            // must retain the $int string for integers outside i64.
            if let Some(n) = self
                .marker("$int")
                .and_then(Value::as_str)
                .filter(|s| {
                    s.strip_prefix('-')
                        .unwrap_or(s)
                        .bytes()
                        .all(|b| b.is_ascii_digit())
                })
                .and_then(|s| s.parse::<f64>().ok())
                .filter(|n| n.is_finite())
            {
                return visitor.visit_f64(n);
            }
            self.deserialize_any(visitor)
        }

        serde::forward_to_deserialize_any! {
            bool i8 i16 i32 i64 i128 u8 u16 u32 u64 u128 f32 char str string
            bytes byte_buf unit unit_struct newtype_struct tuple_struct struct enum
            identifier ignored_any
        }
    }
}

fn plain(v: &serde_json::Value) -> serde_json::Value {
    match v {
        serde_json::Value::Array(items) => items.iter().map(plain).collect(),
        serde_json::Value::Object(map) => {
            if map.len() == 1 {
                // Preserve the dictionary escape while decoding its values.
                if let Some(serde_json::Value::Object(entries)) = map.get("$object") {
                    let fields: serde_json::Value =
                        entries.iter().map(|(k, v)| (k.clone(), plain(v))).collect();
                    return serde_json::json!({"$object": fields});
                }
                if let Some(serde_json::Value::Array(items)) = map.get("$tuple") {
                    return items.iter().map(plain).collect();
                }
                if map.contains_key("$undefined") {
                    return serde_json::Value::Null;
                }
                if let Some(n) = map.get("$int").and_then(|n| n.as_str()) {
                    if let Ok(n) = n.parse::<i64>() {
                        return n.into();
                    }
                    if let Ok(n) = n.parse::<u64>() {
                        return n.into();
                    }
                }
            }
            map.iter().map(|(k, v)| (k.clone(), plain(v))).collect()
        }
        other => other.clone(),
    }
}
`

// hotpathReplayPrelude is fixed replay scaffolding. replayMain appends the match arms after it.
const hotpathReplayPrelude = `
enum Ran {
    Yes,
    Undecoded,
    Unknown,
}

` + hotpathReplayDecode + `
#[hotpath::main]
fn main() {
    std::panic::set_hook(Box::new(|_| {}));
    let mut paths = std::env::args().skip(1);
    let cases = paths.next().expect("the cases file");
    let summary = paths.next().expect("the summary file");
    let text = std::fs::read_to_string(&cases).expect("reading the cases");
    let mut replayed = 0usize;
    let mut undecoded = std::collections::BTreeMap::<String, usize>::new();
    let mut unknown = std::collections::BTreeMap::<String, usize>::new();
    let mut panicked = std::collections::BTreeMap::<String, usize>::new();
    for line in text.lines() {
        let Ok(case) = serde_json::from_str::<serde_json::Value>(line) else {
            continue;
        };
        let name = case["fn"].as_str().or_else(|| case["class"].as_str()).unwrap_or("").to_string();
        match std::panic::catch_unwind(std::panic::AssertUnwindSafe(|| run(&case))) {
            Ok(Ran::Yes) => replayed += 1,
            Ok(Ran::Undecoded) => *undecoded.entry(name).or_default() += 1,
            Ok(Ran::Unknown) => *unknown.entry(name).or_default() += 1,
            Err(_) => *panicked.entry(name).or_default() += 1,
        }
    }
    let out = serde_json::json!({
        "replayed": replayed,
        "undecoded": undecoded,
        "unknown": unknown,
        "panicked": panicked,
    });
    std::fs::write(&summary, out.to_string()).expect("writing the summary");
}

fn run(case: &serde_json::Value) -> Ran {
    let none: &[serde_json::Value] = &[];
    match (case["fn"].as_str(), case["class"].as_str()) {
`
