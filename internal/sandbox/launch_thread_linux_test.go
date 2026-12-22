package sandbox

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// TestSocketChild is not a test: it is what a restricted copy of this binary
// runs. It tries each way to an abstract socket and prints what happened.
func TestSocketChild(t *testing.T) {
	host := os.Getenv("GORMLIN_TEST_SOCKET")
	if host == "" {
		return
	}
	report := func(name string, err error) {
		if err != nil {
			fmt.Printf("%s=refused %v\n", name, err)
			return
		}
		fmt.Printf("%s=ok\n", name)
	}
	conn, err := net.DialTimeout("unix", "@"+host, time.Second)
	if err == nil {
		conn.Close()
	}
	report("host stream", err)
	// A connected pair can still name another address when it sends.
	pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_DGRAM, 0)
	if err == nil {
		err = unix.Sendto(pair[0], []byte("through a pair"), 0, &unix.SockaddrUnix{Name: "@" + host + "-datagram"})
	}
	report("host datagram through a pair", err)
	_, err = unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
	report("stream pair", err)
	own, err := net.Listen("unix", "@"+host+"-own")
	if err == nil {
		if conn, err = net.DialTimeout("unix", "@"+host+"-own", time.Second); err == nil {
			conn.Close()
		}
		own.Close()
	}
	report("own abstract socket", err)
	tcp, err := net.Listen("tcp", "127.0.0.1:0")
	if err == nil {
		tcp.Close()
	}
	report("tcp", err)
	os.Exit(0)
}

func TestLaunchThreadKeepsHostSocketsOut(t *testing.T) {
	abi := landlockABI()
	t.Logf("kernel Landlock ABI %d", abi)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	name := fmt.Sprintf("gormlin-test-%d", time.Now().UnixNano())
	listener, err := net.Listen("unix", "@"+name)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	packets, err := net.ListenPacket("unixgram", "@"+name+"-datagram")
	if err != nil {
		t.Fatal(err)
	}
	defer packets.Close()
	child := func(start func(func())) string {
		cmd := exec.Command(self, "-test.run=^TestSocketChild$")
		cmd.Env = []string{"GORMLIN_TEST_SOCKET=" + name}
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		var err error
		start(func() { err = cmd.Start() })
		if err == nil {
			err = cmd.Wait()
		}
		if err != nil {
			t.Fatalf("child: %v %s", err, out.String())
		}
		return out.String()
	}
	if out := child(func(f func()) { f() }); strings.Contains(out, "refused") {
		t.Fatalf("an unrestricted child must reach all of these: %s", out)
	}
	routes := map[string]int{"seccomp": 0}
	if abi >= landlockScopeABI {
		routes["landlock"] = abi
	}
	for route, abi := range routes {
		thread, err := newLaunchThread(abi)
		if err != nil {
			t.Fatal(err)
		}
		out := child(thread.run)
		t.Logf("%s:\n%s", thread.guard, out)
		if !strings.HasPrefix(thread.guard, route) {
			t.Errorf("guard %q, want %s", thread.guard, route)
		}
		for _, want := range []string{"host stream=refused", "host datagram through a pair=refused", "stream pair=ok", "tcp=ok"} {
			if !strings.Contains(out, want) {
				t.Errorf("%s: want %q", route, want)
			}
		}
		if own := strings.Contains(out, "own abstract socket=ok"); own != (route == "landlock") {
			t.Errorf("%s: own abstract socket ok=%v", route, own)
		}
	}
	// Gormlin itself keeps its sockets.
	if conn, err := net.Dial("unix", "@"+name); err != nil {
		t.Errorf("the restriction reached Gormlin's other threads: %v", err)
	} else {
		conn.Close()
	}
}
