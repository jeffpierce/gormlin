package contextplan

import (
	"encoding/json"
	"errors"
)

// Summary-source views distinguish new preparation from saved cursor formats.
const (
	SourceViewHistorical = "historical-source-v1"
	SourceViewOpaque     = "opaque-literals-v1"
	SourceViewCanonical  = "canonical-v1"
)

// prepareSummarySource chooses what the summarizer sees while keeping the
// extractor's exact retained-source record independent of that view.
func prepareSummarySource(canonical string, priorSealed bool, view string) (string, []RetainedSourceExcerpt, error) {
	if view != SourceViewHistorical && view != SourceViewOpaque && view != SourceViewCanonical {
		return "", nil, errors.New("unknown summary source view")
	}
	legacyView, retained, err := prepareRetainedSource(canonical, priorSealed)
	if err != nil {
		return "", nil, err
	}
	switch view {
	case SourceViewOpaque:
		return legacyView, retained, nil
	case SourceViewCanonical:
		return canonical, retained, nil
	case SourceViewHistorical:
		if !priorSealed || canonical == "" {
			return canonical, retained, nil
		}
		return historicalSealedSource(canonical, retained)
	default:
		panic("validated summary source view fell through")
	}
}

func historicalSealedSource(canonical string, retained []RetainedSourceExcerpt) (string, []RetainedSourceExcerpt, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canonical), &root); err != nil || root == nil {
		return "", nil, errors.New("canonical summary source is not an object")
	}
	var prior string
	if err := json.Unmarshal(root["prior_summary"], &prior); err != nil {
		return "", nil, errors.New("canonical prior summary is not text")
	}
	sealed, err := decodeRetainedEnvelope(prior)
	if err != nil {
		return "", nil, err
	}
	narrative, err := json.Marshal(sealed.Narrative)
	if err != nil {
		return "", nil, errors.New("could not encode prior summary narrative")
	}
	priorData, err := json.Marshal(sealed.Retained)
	if err != nil {
		return "", nil, errors.New("could not encode prior retained source")
	}
	root["prior_summary"] = narrative
	root["prior_retained_source_data"] = priorData
	prepared, err := json.Marshal(root)
	if err != nil {
		return "", nil, errors.New("could not encode historical summary source")
	}
	return string(prepared), retained, nil
}
