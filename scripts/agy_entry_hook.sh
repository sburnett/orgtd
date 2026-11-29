#!/bin/sh
# agy PreInvocation hook for agy_entry.py: see that script's header for
# how to install it. agy runs it before every model call in every
# session, so it exits straight away, injecting nothing, unless
# agy_entry.py started this session and its context hasn't been injected
# yet; only then does it hand over to agy_entry.py --hook.
if [ -z "$AGY_ENTRY_CONTEXT" ] || [ ! -f "$AGY_ENTRY_CONTEXT" ]; then
	echo '{}'
	exit 0
fi
exec "$(dirname "$0")/agy_entry.py" --hook
