package providergeneration

const (
	CodeLedgerRequired      = "ERR-PROVIDER-GENERATION-LEDGER"
	CodeAttemptInvalid      = "ERR-PROVIDER-GENERATION-ATTEMPT"
	CodeRevisionInvalid     = "ERR-PROVIDER-GENERATION-REVISION"
	CodeRoutesInvalid       = "ERR-PROVIDER-GENERATION-ROUTES"
	CodeCapacity            = "ERR-PROVIDER-GENERATION-CAPACITY"
	CodeStaleRevision       = "ERR-PROVIDER-GENERATION-STALE"
	CodeIdentityConflict    = "ERR-PROVIDER-GENERATION-IDENTITY"
	CodeStorage             = "ERR-PROVIDER-GENERATION-STORAGE"
	CodeUncertain           = "ERR-PROVIDER-GENERATION-UNCERTAIN"
	CodeOverflow            = "ERR-PROVIDER-GENERATION-OVERFLOW"
	CodeTransaction         = "ERR-PROVIDER-GENERATION-TRANSACTION"
)

type Error struct{ Code string }

func (e *Error) Error() string {
	if e == nil {
		return "provider generation error"
	}
	return e.Code
}
func failure(code string) error { return &Error{Code: code} }
