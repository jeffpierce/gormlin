#!/bin/sh
# A password store as a Linux desktop has it, in this session only.
printf witness | gnome-keyring-daemon --unlock --components=secrets >/dev/null
exec "$@"
