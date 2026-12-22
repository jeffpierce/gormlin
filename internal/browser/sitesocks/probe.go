package sitesocks

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
)

// A profile that is told to use the listener starts doing so some time later.
// Its owner finds out with a request to the listener's own port, which needs no
// name and no other server: through SOCKS once the profile's connections come
// here, straight while they do not. A page that asks for the port gets the same
// empty answer.

// ownPort reports a SOCKS request for the listener itself.
func (l *Listener) ownPort(host string, port int) bool {
	return l.options.Probed != nil && port == l.Port() && host == "127.0.0.1"
}

// straight answers a client that speaks HTTP instead of SOCKS. Otherwise the
// returned client still has everything to read.
func (l *Listener) straight(client net.Conn) (io.ReadWriter, bool) {
	if l.options.Probed == nil {
		return client, false
	}
	buffered := bufio.NewReader(client)
	if first, err := buffered.Peek(1); err == nil && first[0] == 'G' {
		l.answer(struct {
			io.Reader
			io.Writer
		}{buffered, client}, false)
		return nil, true
	}
	// A SOCKS client says nothing past its request until it is answered, so the
	// buffer is empty when the connection is handed on.
	return struct {
		io.Reader
		io.Writer
	}{buffered, client}, false
}

func (l *Listener) answer(client io.ReadWriter, relayed bool) {
	request, err := http.ReadRequest(bufio.NewReader(io.LimitReader(client, 16<<10)))
	if err != nil {
		return
	}
	l.options.Probed(strings.TrimPrefix(request.URL.Path, "/"), relayed)
	_, _ = io.WriteString(client, "HTTP/1.1 204 No Content\r\nCache-Control: no-store\r\nConnection: close\r\n\r\n")
}
