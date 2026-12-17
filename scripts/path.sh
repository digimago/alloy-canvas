#!/bin/sh
# Prints the absolute form of a path given to make (PROJECT, LAYOUT_DIR,
# GIT_SSH_KEY, ...). make's own path functions split on spaces, so make passes
# paths here in quotes. Understands what a shell would have done before make
# got it: ~ is your home folder and "\ " a space (My\ configs, or a
# path in quotes with the backslash still in it). A relative path is taken
# from the folder make runs in.
set -eu
p=$1
case $p in
"~") p=$HOME ;;
"~/"*) p=$HOME/${p#"~/"} ;;
esac
p=$(printf '%s' "$p" | sed 's/\\ / /g')
case $p in
/*) ;;
*) p=$PWD/$p ;;
esac
# Tidy away ./, ../ and a trailing / where the folder exists (symlinks stay as they are).
if [ -d "$p" ]; then
	p=$(cd "$p" && pwd)
elif [ -d "$(dirname "$p")" ]; then
	p=$(cd "$(dirname "$p")" && pwd)/$(basename "$p")
fi
printf '%s\n' "$p"
