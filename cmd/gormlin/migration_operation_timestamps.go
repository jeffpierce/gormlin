package main

import (
	"github.com/jeffpierce/gormlin/internal/hostmigrations"
)

// The packaged host and schema-complete tests use one later-migration list.
func init() { hostmigrations.RegisterAll() }
