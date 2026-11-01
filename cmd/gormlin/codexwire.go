package main

import (
	"encoding/json"
)

func remarshal(params, out any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
