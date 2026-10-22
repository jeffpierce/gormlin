package usage

import "github.com/jeffpierce/gormlin/internal/seam"

type effectRefusal struct{ cause error }

func (e effectRefusal) Error() string           { return e.cause.Error() }
func (e effectRefusal) Unwrap() error           { return e.cause }
func (e effectRefusal) NoEffectQualified() bool { return true }

func refusedBeforeEffect(view seam.UsageAttemptView, cause error) error {
	if view.EffectAt != nil {
		return cause // An already possible effect cannot be refunded.
	}
	return effectRefusal{cause: cause}
}
