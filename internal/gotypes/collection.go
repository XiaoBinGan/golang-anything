package gotypes

// NestedCollection reports whether typ is a bounded two-layer collection over the same JSON-safe
// scalar leaves struct fields carry: slices and string-keyed maps of int, int64, uint8, byte,
// string or bool. A byte slice inside another collection stays out because encoding/json turns it
// into base64 rather than a number array; floats, named leaves, arrays and deeper nesting stay out
// as well. Direct scalar slices and scalar maps are covered by the analyzer's one-layer rules.
func NestedCollection(typ string) bool {
	layers, ok := collectionLayers(typ, 0)
	return ok && layers >= 2
}

// collectionLayers walks one canonical collection layer at a time and returns the number of
// slice/map layers above the leaf. It mirrors the bounded struct field grammar so direct calls and
// struct fields accept exactly the same two-layer shapes.
func collectionLayers(typ string, layers int) (int, bool) {
	elem, isMap, ok := SplitCollection(typ)
	if !ok {
		return layers, scalarField(typ) && layers <= 2
	}
	if layers >= 2 {
		return 0, false
	}
	if layers > 0 && !isMap && (elem == "byte" || elem == "uint8") {
		return 0, false
	}
	return collectionLayers(elem, layers+1)
}
