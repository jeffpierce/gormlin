package tools

import "context"

// PersonalPalaceDatabase returns the database captured with the accepted
// standing-agent definition. Outside that dispatch snapshot it is empty.
func PersonalPalaceDatabase(ctx context.Context) string {
	return ExecutionContextFrom(ctx).PersonalPalaceDatabase
}

// ResolvePalaceDatabase applies explicit, captured personal, then global default to a
// scalar database argument. Plural scopes and crosslink endpoint pairs must
// not use this helper because their explicit scope is part of the request.
func ResolvePalaceDatabase(ctx context.Context, database string) string {
	if database != "" {
		return database
	}
	if personal := PersonalPalaceDatabase(ctx); personal != "" {
		return personal
	}
	value, _ := ctx.Value(palaceDefaultKey{}).(palaceDefault)
	return value.database
}
