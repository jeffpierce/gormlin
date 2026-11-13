package seam

import (
	"fmt"
	"net"
	"strings"
)

// FaceListenIsLoopback reports whether address is host:port with a loopback IP
// literal host. A name ("localhost") is not a literal and an empty host
// (":8080") binds every interface, so neither counts.
func FaceListenIsLoopback(address string) bool {
	host, _, err := net.SplitHostPort(strings.TrimSpace(address))
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ValidateFaceBind is the one rule for where a face may listen: a loopback IP
// literal, unless the face config sets allow_remote (project lead, 2026-11-01). The
// receipt of a face bound with allow_remote names the flag.
func ValidateFaceBind(face FaceConfig) error {
	address := face.ListenAddress()
	if err := ValidateFaceListen(address); err != nil {
		return err
	}
	if !face.AllowRemote && !FaceListenIsLoopback(address) {
		return fmt.Errorf("tool face %s would listen on %s, which is not a loopback IP literal; "+
			"use 127.0.0.1 or set allow_remote on this face to serve other machines", face.Identity(), address)
	}
	return nil
}
