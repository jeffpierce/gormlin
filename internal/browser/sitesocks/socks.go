package sitesocks

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
)

// The part of SOCKS5 (RFC 1928) Chromium speaks: no authentication, CONNECT.
const (
	socksVersion     = 5
	replyDone        = 0
	replyNotAllowed  = 2
	replyUnreachable = 4
	replyNoCommand   = 7
	replyNoAddress   = 8
)

var errNotSOCKS = errors.New("not a SOCKS5 client")

func handshake(conn io.ReadWriter) (host string, port int, err error) {
	var head [2]byte
	if _, err = io.ReadFull(conn, head[:]); err != nil {
		return "", 0, err
	}
	if head[0] != socksVersion {
		return "", 0, errNotSOCKS
	}
	methods := make([]byte, head[1])
	if _, err = io.ReadFull(conn, methods); err != nil {
		return "", 0, err
	}
	open := false
	for _, m := range methods {
		open = open || m == 0
	}
	if !open {
		_, _ = conn.Write([]byte{socksVersion, 0xff})
		return "", 0, errors.New("the client offers no method without authentication")
	}
	if _, err = conn.Write([]byte{socksVersion, 0}); err != nil {
		return "", 0, err
	}
	var request [4]byte
	if _, err = io.ReadFull(conn, request[:]); err != nil {
		return "", 0, err
	}
	if request[0] != socksVersion {
		return "", 0, errNotSOCKS
	}
	if request[1] != 1 {
		_ = reply(conn, replyNoCommand)
		return "", 0, fmt.Errorf("command %d is not CONNECT", request[1])
	}
	size := 0
	switch request[3] {
	case 1:
		size = net.IPv4len
	case 4:
		size = net.IPv6len
	case 3:
		var n [1]byte
		if _, err = io.ReadFull(conn, n[:]); err != nil {
			return "", 0, err
		}
		size = int(n[0])
	}
	if size == 0 {
		_ = reply(conn, replyNoAddress)
		return "", 0, fmt.Errorf("address type %d is not usable", request[3])
	}
	address := make([]byte, size+2)
	if _, err = io.ReadFull(conn, address); err != nil {
		return "", 0, err
	}
	port = int(binary.BigEndian.Uint16(address[size:]))
	if request[3] == 3 {
		return string(address[:size]), port, nil
	}
	return net.IP(address[:size]).String(), port, nil
}

func reply(conn io.Writer, code byte) error {
	_, err := conn.Write([]byte{socksVersion, code, 0, 1, 0, 0, 0, 0, 0, 0})
	return err
}

var buffers = sync.Pool{New: func() any { b := make([]byte, copyBuffer); return &b }}

// pipe copies both ways until both sides are done. One side ending its stream
// ends the other's input only.
func pipe(client, server net.Conn) {
	var both sync.WaitGroup
	both.Add(2)
	one := func(to, from net.Conn) {
		defer both.Done()
		buffer := buffers.Get().(*[]byte)
		defer buffers.Put(buffer)
		// Bare Reader and Writer, so the copy uses this buffer and no other.
		_, err := io.CopyBuffer(struct{ io.Writer }{to}, struct{ io.Reader }{from}, *buffer)
		if half, ok := to.(*net.TCPConn); err == nil && ok {
			_ = half.CloseWrite()
			return
		}
		_ = to.Close()
		_ = from.Close()
	}
	go one(server, client)
	go one(client, server)
	both.Wait()
}
