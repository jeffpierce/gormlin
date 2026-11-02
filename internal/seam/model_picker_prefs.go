package seam

// ModelPickerRef names one model on one account: the unit an operator pins or
// the picker records as recently used. AccountID is a provider account id.
type ModelPickerRef struct {
	AccountID string `json:"account_id"`
	ModelID   string `json:"model_id"`
}

// ModelPickerPrefs are the operator's picker preferences, stored in the
// configuration home (settings.json) so they survive profile resets and are
// shared by every surface. Recent is newest first. Both lists are the value:
// a patch replaces them whole.
type ModelPickerPrefs struct {
	Pinned []ModelPickerRef `json:"pinned"`
	Recent []ModelPickerRef `json:"recent"`
}

const (
	MaxPinnedModels = 100
	MaxRecentModels = 20
)
