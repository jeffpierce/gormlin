//go:build !darwin

package discord

import "github.com/zalando/go-keyring"

// keyringAdapter is the stock go-keyring store on Windows and Linux.
type keyringAdapter struct{}

func (keyringAdapter) Set(service, user, secret string) error {
	return keyring.Set(service, user, secret)
}
func (keyringAdapter) Get(service, user string) (string, error) { return keyring.Get(service, user) }
func (keyringAdapter) Delete(service, user string) error        { return keyring.Delete(service, user) }
func (keyringAdapter) DeleteAll(service string) error           { return keyring.DeleteAll(service) }
