package credentialauthority

func zeroMaterial(value []byte) {
	for i := range value {
		value[i] = 0
	}
}
