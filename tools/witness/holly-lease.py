"""Hold a Linux write lease until stdin closes, and report a conflicting open."""
import fcntl
import os
import signal
import sys

signal.signal(signal.SIGIO, lambda *_: print("lease-blocked", flush=True))
with open(sys.argv[1], "r+") as leased:
    fcntl.fcntl(leased, fcntl.F_SETOWN, os.getpid())
    fcntl.fcntl(leased, fcntl.F_SETLEASE, fcntl.F_WRLCK)
    print("lease-ready", flush=True)
    sys.stdin.read()
    fcntl.fcntl(leased, fcntl.F_SETLEASE, fcntl.F_UNLCK)
    print("lease-released", flush=True)
