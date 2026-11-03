package sso

import "github.com/jeffpierce/gormlin/internal/sealedfile"

// VaultName is the sealed file that holds the refresh token.
const VaultName = "sso-refresh"

// OpenSealedVault is the Vault over internal/sealedfile. An error (the OS
// secret store cannot protect the key) means no vault: sessions then last only
// while Gormlin runs, never in plain text.
func OpenSealedVault(dataRoot string) (Vault, error) {
	if _, err := sealedfile.Open(dataRoot, VaultName); err != nil {
		return nil, err
	}
	return sealedVault{root: dataRoot}, nil
}

// sealedVault opens the sealed file for each operation. sealedfile.Remove
// retires its File (the key goes with the data), so a sign-out followed by a
// sign-in needs a fresh Open, and a failed removal can be retried. The
// Authority serializes the calls.
type sealedVault struct{ root string }

func (v sealedVault) Read() ([]byte, error) {
	f, err := sealedfile.Open(v.root, VaultName)
	if err != nil {
		return nil, err
	}
	return f.Read()
}

func (v sealedVault) Write(plain []byte) error {
	f, err := sealedfile.Open(v.root, VaultName)
	if err != nil {
		return err
	}
	return f.Write(plain)
}

func (v sealedVault) Remove() error {
	f, err := sealedfile.Open(v.root, VaultName)
	if err != nil {
		return err
	}
	return f.Remove()
}
