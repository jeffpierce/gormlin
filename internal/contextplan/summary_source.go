package contextplan

import (
	"encoding/json"
	"errors"
)

// Summary-source views distinguish new preparation from saved cursor formats.
// Exact spans is the view new preparation uses: each exact span replaced in
// place by its ⟦R<id>⟧ placeholder, the prior narrative as sealed. Historical
// and canonical remain for saved cursors. The retired opaque-literals-v1 view
// (whole paragraphs replaced) no longer requalifies.
const (
	SourceViewSpans      = "exact-spans-v1"
	SourceViewHistorical = "historical-source-v1"
	SourceViewCanonical  = "canonical-v1"
)

// prepareSummarySource chooses what the summarizer sees while keeping the
// exact retained-source record, and the chain's drop record, independent of
// that view.
func prepareSummarySource(canonical string, priorSealed bool, view string) (string, []RetainedSourceExcerpt, *RetainedDrop, error) {
	if view != SourceViewSpans && view != SourceViewHistorical && view != SourceViewCanonical {
		return "", nil, nil, errors.New("unknown summary source view")
	}
	spansView, retained, dropped, err := prepareRetainedSource(canonical, priorSealed)
	if err != nil {
		return "", nil, nil, err
	}
	switch view {
	case SourceViewSpans:
		return spansView, retained, dropped, nil
	case SourceViewCanonical:
		return canonical, retained, dropped, nil
	case SourceViewHistorical:
		if !priorSealed || canonical == "" {
			return canonical, retained, dropped, nil
		}
		historical, err := historicalSealedSource(canonical)
		return historical, retained, dropped, err
	default:
		panic("validated summary source view fell through")
	}
}

func historicalSealedSource(canonical string) (string, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(canonical), &root); err != nil || root == nil {
		return "", errors.New("canonical summary source is not an object")
	}
	var prior string
	if err := json.Unmarshal(root["prior_summary"], &prior); err != nil {
		return "", errors.New("canonical prior summary is not text")
	}
	sealed, err := decodeRetainedEnvelope(prior)
	if err != nil {
		return "", err
	}
	narrative, err := json.Marshal(sealed.Narrative)
	if err != nil {
		return "", errors.New("could not encode prior summary narrative")
	}
	priorData, err := json.Marshal(sealed.Retained)
	if err != nil {
		return "", errors.New("could not encode prior retained source")
	}
	root["prior_summary"] = narrative
	root["prior_retained_source_data"] = priorData
	prepared, err := json.Marshal(root)
	if err != nil {
		return "", errors.New("could not encode historical summary source")
	}
	return string(prepared), nil
}
