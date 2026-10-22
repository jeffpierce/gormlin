package providergeneration

const (
	CodeLedgerRequired      = "ERR-PROVIDER-GENERATION-LEDGER"
	CodeAttemptInvalid      = "ERR-PROVIDER-GENERATION-ATTEMPT"
	CodeRevisionInvalid     = "ERR-PROVIDER-GENERATION-REVISION"
	CodeRoutesInvalid       = "ERR-PROVIDER-GENERATION-ROUTES"
	CodeCapacity            = "ERR-PROVIDER-GENERATION-CAPACITY"
	CodeAttemptConflict     = "ERR-PROVIDER-GENERATION-ATTEMPT-CONFLICT"
	CodeStaleRevision       = "ERR-PROVIDER-GENERATION-STALE"
	CodeIdentityConflict    = "ERR-PROVIDER-GENERATION-IDENTITY"
	CodeStorage             = "ERR-PROVIDER-GENERATION-STORAGE"
	CodeUncertain           = "ERR-PROVIDER-GENERATION-UNCERTAIN"
	CodeOverflow            = "ERR-PROVIDER-GENERATION-OVERFLOW"
	CodeTransaction         = "ERR-PROVIDER-GENERATION-TRANSACTION"
	CodeLedgerMismatch      = "ERR-PROVIDER-GENERATION-LEDGER-MISMATCH"
	CodeReservationMissing  = "ERR-PROVIDER-GENERATION-RESERVATION-MISSING"
	CodeReservationMismatch = "ERR-PROVIDER-GENERATION-RESERVATION-MISMATCH"
)

type Error struct{ Code string }

func (e *Error) Error() string {
	if e == nil {
		return "provider generation error"
	}
	return e.Code
}
func failure(code string) error { return &Error{Code: code} }
