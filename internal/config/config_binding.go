package config

import (
	"fmt"

	"github.com/jeffpierce/gormlin/contracts/catalog"
)

func mustBinding(name string, load func() (catalog.ModelBinding, error)) catalog.ModelBinding {
	binding, err := load()
	if err != nil {
		panic(fmt.Errorf("config: load %s binding: %w", name, err))
	}
	return binding
}
