#!/bin/sh
# Put here by box. (This line marks the file as box's own to replace.)
# Runs a program with the variables box brought for this session:
#
#   box-env PROGRAM [ARGUMENT...]
#
# Only that program gets them, not every shell and whatever runs in it. With
# no program it prints them, for a shell that wants them all: eval "$(box-env)".
# Without a session of box there are none, and the program runs as it is.
vars=$HOME/.local/state/box/env

if [ $# -eq 0 ]; then
  if [ -r "$vars" ]; then cat "$vars"; fi
  exit 0
fi

if [ -r "$vars" ]; then . "$vars"; fi
exec "$@"
