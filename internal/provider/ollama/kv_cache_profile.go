package ollama

import (
	"encoding/json"
	"strings"
)

type kvCacheLayer struct {
	headCountKV int64
	keyLength   int64
	valueLength int64
	keyBytes    float64
	valueBytes  float64
	sliding     bool
}

type kvCacheProfile struct {
	layers        []kvCacheLayer
	slidingWindow int64
	known         bool
	cause         string
}

func parseKVCacheProfile(info map[string]json.RawMessage) kvCacheProfile {
	blockCount, ok := modelInfoInt(info, "block_count")
	if !ok || blockCount < 1 || blockCount > 4096 {
		return kvCacheProfile{cause: "block_count_unavailable"}
	}
	headKV, ok := modelInfoInts(info, "attention.head_count_kv")
	if !ok {
		return kvCacheProfile{cause: "attention_head_count_kv_unavailable"}
	}
	headKV, ok = expandLayerInts(headKV, int(blockCount))
	if !ok {
		return kvCacheProfile{cause: "attention_head_count_kv_layer_count_mismatch"}
	}
	keyLength, keyOK := modelInfoInts(info, "attention.key_length")
	valueLength, valueOK := modelInfoInts(info, "attention.value_length")
	if !keyOK || !valueOK {
		var fallbackOK bool
		keyLength, valueLength, fallbackOK = inferredHeadLengths(info)
		if !fallbackOK {
			return kvCacheProfile{cause: "attention_key_value_lengths_unavailable"}
		}
	}
	keyLength, keyOK = expandLayerInts(keyLength, int(blockCount))
	valueLength, valueOK = expandLayerInts(valueLength, int(blockCount))
	if !keyOK || !valueOK {
		return kvCacheProfile{cause: "attention_dimensions_layer_count_mismatch"}
	}
	slidingWindow, _ := modelInfoInt(info, "attention.sliding_window")
	pattern, hasPattern := modelInfoBools(info, "attention.sliding_window_pattern")
	if hasPattern {
		pattern, ok = expandLayerBools(pattern, int(blockCount))
		if !ok {
			return kvCacheProfile{cause: "sliding_window_pattern_layer_count_mismatch"}
		}
		if slidingWindow < 1 {
			for _, sliding := range pattern {
				if sliding {
					return kvCacheProfile{cause: "sliding_window_length_unavailable"}
				}
			}
		}
	} else {
		// Without a layer pattern the safe estimate treats every block as full
		// attention. This ignores any sliding-window savings rather than
		// promising a larger context than the metadata proves will fit.
		pattern = make([]bool, blockCount)
	}
	keySWA := keyLength
	if values, found := modelInfoInts(info, "attention.key_length_swa"); found {
		if keySWA, ok = expandLayerInts(values, int(blockCount)); !ok {
			return kvCacheProfile{cause: "sliding_key_length_layer_count_mismatch"}
		}
	}
	valueSWA := valueLength
	if values, found := modelInfoInts(info, "attention.value_length_swa"); found {
		if valueSWA, ok = expandLayerInts(values, int(blockCount)); !ok {
			return kvCacheProfile{cause: "sliding_value_length_layer_count_mismatch"}
		}
	}
	keyBytes, valueBytes, ok := modelKVElementSizes(info)
	if !ok {
		return kvCacheProfile{cause: "kv_cache_element_type_unrecognized"}
	}
	layers := make([]kvCacheLayer, blockCount)
	for i := range layers {
		k, v := keyLength[i], valueLength[i]
		if pattern[i] {
			k, v = keySWA[i], valueSWA[i]
		}
		if headKV[i] < 0 || k < 0 || v < 0 {
			return kvCacheProfile{cause: "negative_kv_cache_dimension"}
		}
		layers[i] = kvCacheLayer{headCountKV: headKV[i], keyLength: k, valueLength: v,
			keyBytes: keyBytes, valueBytes: valueBytes, sliding: pattern[i]}
	}
	return kvCacheProfile{layers: layers, slidingWindow: slidingWindow, known: true}
}

func inferredHeadLengths(info map[string]json.RawMessage) ([]int64, []int64, bool) {
	embedding, ok := modelInfoInt(info, "embedding_length")
	if !ok || embedding < 1 {
		return nil, nil, false
	}
	heads, ok := modelInfoInts(info, "attention.head_count")
	if !ok {
		return nil, nil, false
	}
	lengths := make([]int64, len(heads))
	for i, count := range heads {
		if count < 1 || embedding%count != 0 {
			return nil, nil, false
		}
		lengths[i] = embedding / count
	}
	return lengths, append([]int64(nil), lengths...), true
}

func modelInfoInt(info map[string]json.RawMessage, suffix string) (int64, bool) {
	values, ok := modelInfoInts(info, suffix)
	if !ok || len(values) != 1 {
		return 0, false
	}
	return values[0], true
}

func modelInfoInts(info map[string]json.RawMessage, suffix string) ([]int64, bool) {
	raw, ok := modelInfoValue(info, suffix)
	if !ok {
		return nil, false
	}
	var value int64
	if json.Unmarshal(raw, &value) == nil {
		return []int64{value}, true
	}
	var values []int64
	if json.Unmarshal(raw, &values) == nil && len(values) > 0 {
		return values, true
	}
	return nil, false
}

func modelInfoBools(info map[string]json.RawMessage, suffix string) ([]bool, bool) {
	raw, ok := modelInfoValue(info, suffix)
	if !ok {
		return nil, false
	}
	var value bool
	if json.Unmarshal(raw, &value) == nil {
		return []bool{value}, true
	}
	var values []bool
	if json.Unmarshal(raw, &values) == nil && len(values) > 0 {
		return values, true
	}
	return nil, false
}

func modelInfoValue(info map[string]json.RawMessage, suffix string) (json.RawMessage, bool) {
	var architecture string
	if raw := info["general.architecture"]; len(raw) > 0 {
		_ = json.Unmarshal(raw, &architecture)
	}
	if architecture != "" {
		if raw, ok := info[architecture+"."+suffix]; ok {
			return raw, true
		}
	}
	if raw, ok := info[suffix]; ok {
		return raw, true
	}
	var found json.RawMessage
	for key, raw := range info {
		if strings.HasSuffix(key, "."+suffix) {
			if found != nil {
				return nil, false
			}
			found = raw
		}
	}
	return found, found != nil
}

func expandLayerInts(values []int64, layers int) ([]int64, bool) {
	if len(values) == 1 {
		out := make([]int64, layers)
		for i := range out {
			out[i] = values[0]
		}
		return out, true
	}
	if layers%len(values) != 0 {
		return nil, false
	}
	out := make([]int64, layers)
	for i := range out {
		out[i] = values[i%len(values)]
	}
	return out, true
}

func expandLayerBools(values []bool, layers int) ([]bool, bool) {
	if len(values) == 1 {
		out := make([]bool, layers)
		for i := range out {
			out[i] = values[0]
		}
		return out, true
	}
	if layers%len(values) != 0 {
		return nil, false
	}
	out := make([]bool, layers)
	for i := range out {
		out[i] = values[i%len(values)]
	}
	return out, true
}

func modelKVElementSizes(info map[string]json.RawMessage) (float64, float64, bool) {
	key, value := "f16", "f16"
	if raw, ok := modelInfoValue(info, "attention.key_cache_type"); ok {
		if json.Unmarshal(raw, &key) != nil {
			return 0, 0, false
		}
	}
	if raw, ok := modelInfoValue(info, "attention.value_cache_type"); ok {
		if json.Unmarshal(raw, &value) != nil {
			return 0, 0, false
		}
	}
	if raw, ok := modelInfoValue(info, "attention.kv_cache_type"); ok {
		var shared string
		if json.Unmarshal(raw, &shared) != nil {
			return 0, 0, false
		}
		key, value = shared, shared
	}
	keyBytes, keyOK := kvTypeBytes(key)
	valueBytes, valueOK := kvTypeBytes(value)
	return keyBytes, valueBytes, keyOK && valueOK
}

func kvTypeBytes(name string) (float64, bool) {
	switch strings.ToLower(name) {
	case "f16", "bf16":
		return 2, true
	case "f32":
		return 4, true
	case "q8_0":
		return 34.0 / 32, true
	case "q8_1":
		return 36.0 / 32, true
	case "q5_0":
		return 22.0 / 32, true
	case "q5_1":
		return 24.0 / 32, true
	case "q4_0":
		return 18.0 / 32, true
	case "q4_1":
		return 20.0 / 32, true
	default:
		return 0, false
	}
}

func (p kvCacheProfile) bytesForContext(tokens int64) float64 {
	if !p.known || tokens <= 0 {
		return 0
	}
	var total float64
	for _, layer := range p.layers {
		layerTokens := tokens
		if layer.sliding && p.slidingWindow > 0 && layerTokens > p.slidingWindow {
			layerTokens = p.slidingWindow
		}
		total += float64(layerTokens) * float64(layer.headCountKV) *
			(float64(layer.keyLength)*layer.keyBytes + float64(layer.valueLength)*layer.valueBytes)
	}
	return total
}

func (p kvCacheProfile) bytesPerTokenAt(tokens int64) float64 {
	if tokens <= 0 {
		return 0
	}
	return p.bytesForContext(tokens) / float64(tokens)
}
