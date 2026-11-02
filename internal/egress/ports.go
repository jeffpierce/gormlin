package egress

import (
	"net"
	"sync"
)

// ownPorts counts the TCP ports Gormlin itself listens on. An agent must not
// reach them through loopback or a local interface address, in any mode.
var ownPorts = struct {
	mu    sync.Mutex
	ports map[int]int
}{ports: map[int]int{}}

// RegisterListener records a listener's port as Gormlin's own and returns the
// function that forgets it. Non-TCP addresses are ignored (nothing to reach by IP).
func RegisterListener(addr net.Addr) (unregister func()) {
	tcp, ok := addr.(*net.TCPAddr)
	if !ok || tcp.Port == 0 {
		return func() {}
	}
	port := tcp.Port
	ownPorts.mu.Lock()
	ownPorts.ports[port]++
	ownPorts.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			ownPorts.mu.Lock()
			if ownPorts.ports[port]--; ownPorts.ports[port] <= 0 {
				delete(ownPorts.ports, port)
			}
			ownPorts.mu.Unlock()
		})
	}
}

func isOwnPort(port int) bool {
	ownPorts.mu.Lock()
	defer ownPorts.mu.Unlock()
	return ownPorts.ports[port] > 0
}

// reachesThisMachine reports whether ip addresses this host: loopback, the
// unspecified address, or one of its interface addresses.
func reachesThisMachine(ip net.IP) bool {
	if ip.IsLoopback() || ip.IsUnspecified() {
		return true
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return false
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return true
		}
	}
	return false
}
