package recording

// python_initialized may re-encode imported dataclass instances, but upstream keeps ordinary
// dictionaries and keyword arguments order-sensitive: their key order is observable. Go's decoded
// maps lose that order, so InspectCases calls this node walk in addition to validatePythonInitialized.
// The latter compares values; this walk follows recording.rs's initialized_slot/map/array rules and
// requires the raw and saved objects to have the same keys in the same order.

func pythonDescriptorNode(node *jsonNode) *jsonNode {
	if node == nil || node.kind != jsonObject || len(node.fields) != 2 {
		return nil
	}
	attrs := node.field("attrs")
	descriptor := node.field("$object")
	if attrs == nil || attrs.kind != jsonObject || descriptor == nil ||
		descriptor.kind != jsonObject || len(descriptor.fields) != 2 {
		return nil
	}
	module := descriptor.field("$module")
	name := descriptor.field("name")
	if module == nil || module.kind != jsonString || name == nil || name.kind != jsonString {
		return nil
	}
	return descriptor
}

func sameJSONNode(left, right *jsonNode) bool {
	return left != nil && right != nil && left.equal(right)
}

// initializedSlotNode is initialized_slot with JSON object order retained. A dataclass descriptor
// only keeps its class and module: its attrs may be rewritten by defaults or __post_init__. A
// one-key literal dictionary wrapper ($object) is not itself a dataclass descriptor, so its values
// still compare with the order of an ordinary object.
func initializedSlotNode(raw, saved *jsonNode) bool {
	if raw == nil || saved == nil {
		return raw == saved
	}
	if descriptor := pythonDescriptorNode(raw); descriptor != nil {
		other := pythonDescriptorNode(saved)
		return other != nil &&
			sameJSONNode(descriptor.field("$module"), other.field("$module")) &&
			sameJSONNode(descriptor.field("name"), other.field("name"))
	}
	switch raw.kind {
	case jsonArray:
		if saved.kind != jsonArray || len(raw.items) != len(saved.items) {
			return false
		}
		for i := range raw.items {
			if !initializedSlotNode(raw.items[i], saved.items[i]) {
				return false
			}
		}
		return true
	case jsonObject:
		if len(raw.fields) == 1 && raw.fields[0].key == "$object" &&
			raw.fields[0].value.kind == jsonObject {
			if saved.kind != jsonObject || len(saved.fields) != 1 ||
				saved.fields[0].key != "$object" || saved.fields[0].value.kind != jsonObject {
				return false
			}
			return initializedMapNode(raw.fields[0].value, saved.fields[0].value)
		}
		return initializedMapNode(raw, saved)
	default:
		return sameJSONValue(raw.scalar, saved.scalar)
	}
}

func initializedMapNode(raw, saved *jsonNode) bool {
	if raw.kind != jsonObject || saved.kind != jsonObject || len(raw.fields) != len(saved.fields) {
		return false
	}
	for i := range raw.fields {
		if raw.fields[i].key != saved.fields[i].key ||
			!initializedSlotNode(raw.fields[i].value, saved.fields[i].value) {
			return false
		}
	}
	return true
}

func initializedArgsNode(raw, saved *jsonNode) bool {
	if raw == nil || saved == nil || raw.kind != jsonArray || saved.kind != jsonArray ||
		len(raw.items) != len(saved.items) {
		return false
	}
	for i := range raw.items {
		if !initializedSlotNode(raw.items[i], saved.items[i]) {
			return false
		}
	}
	return true
}

// initializedCallsNode compares the saved calls object, whose keys are canonical zero-based method
// indices. The keys themselves name raw calls rather than observable user data; their values are
// argument lists and follow the same order rules.
func initializedCallsNode(saved, rawCalls *jsonNode) bool {
	if saved == nil || saved.kind != jsonObject || len(saved.fields) == 0 ||
		rawCalls == nil || rawCalls.kind != jsonArray {
		return false
	}
	for _, field := range saved.fields {
		number := 0
		if field.key == "" {
			return false
		}
		for _, c := range field.key {
			if c < '0' || c > '9' {
				return false
			}
			number = number*10 + int(c-'0')
			if number > len(rawCalls.items) {
				return false
			}
		}
		if number >= len(rawCalls.items) || (len(field.key) > 1 && field.key[0] == '0') {
			return false
		}
		call := rawCalls.items[number]
		if call == nil || call.kind != jsonObject || !initializedArgsNode(call.field("args"), field.value) {
			return false
		}
	}
	return true
}

// pythonInitializedOrderOK reports whether the python_initialized snapshot has the same object
// order as the scenario it supplements. It assumes validatePythonInitialized already accepted the
// snapshot's shape and values; this pass adds only the ordering rule Go's maps cannot express.
func pythonInitializedOrderOK(scenario *jsonNode) bool {
	if scenario == nil || scenario.kind != jsonObject {
		return false
	}
	snapshot := scenario.field("python_initialized")
	if snapshot == nil || snapshot.kind != jsonObject || len(snapshot.fields) == 0 {
		return false
	}
	fn := scenario.field("fn")
	class := scenario.field("class")
	function := fn != nil && fn.kind == jsonString && class == nil
	isClass := class != nil && class.kind == jsonString && fn == nil
	for _, field := range snapshot.fields {
		var ok bool
		switch field.key {
		case "args":
			ok = function && initializedArgsNode(scenario.field("args"), field.value)
		case "kwargs":
			ok = function && initializedMapNode(scenario.field("kwargs"), field.value)
		case "ctor":
			ok = isClass && initializedArgsNode(scenario.field("ctor"), field.value)
		case "calls":
			ok = isClass && !firstResultFailed(scenario.field("results")) &&
				initializedCallsNode(field.value, scenario.field("calls"))
		default:
			return false
		}
		if !ok {
			return false
		}
	}
	return true
}

func firstResultFailed(results *jsonNode) bool {
	return results != nil && results.kind == jsonArray && len(results.items) > 0 &&
		results.items[0] != nil && results.items[0].kind == jsonObject &&
		results.items[0].field("error") != nil
}
