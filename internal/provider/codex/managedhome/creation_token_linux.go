//go:build linux

package managedhome

import "github.com/jeffpierce/gormlin/internal/hostprocess"

func validCreationToken(token string) bool {
	return hostprocess.ValidCreationToken(token)
}
