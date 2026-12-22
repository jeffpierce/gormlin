package systemproxy

import (
	"fmt"
	"os/exec"
)

func configured() (string, error) {
	out, err := exec.Command("/usr/sbin/scutil", "--proxy").Output()
	if err != nil {
		return "", fmt.Errorf("scutil --proxy: %w", err)
	}
	return parseScutil(string(out)), nil
}
