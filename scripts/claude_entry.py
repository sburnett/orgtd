#!/usr/bin/env python3
"""Start a Claude Code session seeded with the org entry you're on.

Meant to be run by orgtd's :run with context = true (see README's
"Passing context to a command"):

    [[commands]]
    name = "claude"
    command = "~/git/orgtd/scripts/claude_entry.py"
    context = true

Then ":run claude" on an entry (or on a visual selection) opens Claude
Code with the entry in its system prompt: the entry itself, everything
under it, and each ancestor heading's own notes. Claude opens by
summarizing the task and proposing a first step. Anything after the
command name is passed on to claude, e.g. ":run claude --model opus".

Claude starts in the directory named by a PROJECT_DIR property on the
entry or, failing that, the nearest ancestor that has one, so setting it
once on a project heading covers every task under it:

    * Orgtd
      :PROPERTIES:
      :PROJECT_DIR: ~/git/orgtd
      :END:

"~" is expanded, and a relative path is relative to the org directory.
With no PROJECT_DIR, Claude starts in the org directory. The org
directory is always made available to Claude (--add-dir), so it can
update your notes when asked; orgtd reloads any file changed once
Claude exits.

Each new session's ID is saved in a CLAUDE_SESSION property on the
entry, and the next ":run claude" there resumes that session instead
of starting another, with the system prompt refreshed from your notes
as they are now. Only the latest ID is kept. A new session starts
instead when the saved one can't be found (it was deleted, or the
entry's PROJECT_DIR changed, since Claude Code keeps sessions per
directory). Nothing is saved when you run it on several entries at
once, or on an entry without a property drawer.

A session runs in one place at a time: ":run claude" on an entry whose
session is still open elsewhere (another orgtd instance, say) refuses,
rather than opening the same conversation twice and having both write
to it. The lock is a flock(2) on a file named after the session ID,
under a per-user directory in the system temp directory, held by this
script while Claude runs (it waits for Claude rather than exec'ing it,
so the lock isn't inherited by anything Claude leaves running). The OS
releases it when the script exits, even on a crash.

Environment:
    CLAUDE_ENTRY_BIN      program to run instead of "claude"
    CLAUDE_ENTRY_DRY_RUN  if set, print the directory, arguments and
                          system prompt instead of starting Claude
"""

import json
import os
import re
import sys
import uuid

from orgtd_entry import fail, lock_session, prepare, run

SESSION_PROPERTY = "CLAUDE_SESSION"


def session_exists(session_id, workdir):
    """Whether Claude Code has a transcript of session_id for workdir.
    It keeps them under ~/.claude/projects (or $CLAUDE_CONFIG_DIR), in a
    directory named after the working directory with every character
    other than a letter or digit replaced by "-"."""
    try:
        session_id = str(uuid.UUID(session_id))
    except ValueError:
        return False
    config = os.environ.get("CLAUDE_CONFIG_DIR") or os.path.expanduser("~/.claude")
    for d in {os.path.abspath(workdir), os.path.realpath(workdir)}:
        name = re.sub(r"[^A-Za-z0-9]", "-", d)
        if os.path.isfile(os.path.join(config, "projects", name, session_id + ".jsonl")):
            return True
    return False


def main():
    launch = prepare()
    workdir, org_dir, system_prompt = launch.workdir, launch.org_dir, launch.system_prompt
    dry_run = bool(os.environ.get("CLAUDE_ENTRY_DRY_RUN"))
    prog = os.environ.get("CLAUDE_ENTRY_BIN", "claude")

    # Resume the entry's saved session if Claude Code still has it, else
    # start a new one and save its ID on the entry. Only for a single
    # entry: one session ID on several entries would be confusing.
    #
    # The saved session is locked before checking that it exists: a
    # session started moments ago elsewhere may not have written its
    # transcript yet, and must still count as running.
    session_args, lock = [], None
    if len(launch.entries) == 1:
        saved = launch.saved_session(SESSION_PROPERTY)
        if saved:
            lock, holder = lock_session(saved)
            if lock is None:
                by = f" (by claude_entry, pid {holder})" if holder else ""
                fail(f"this entry's Claude session {saved} is already open elsewhere{by}; carry on there, or quit it first")
        if saved and session_exists(saved, workdir):
            session_args = ["--resume", saved]
        else:
            if lock is not None:
                os.close(lock)
            session_id = str(uuid.uuid4())
            lock, _ = lock_session(session_id)
            session_args = ["--session-id", session_id]
            launch.save_session(SESSION_PROPERTY, session_id, dry_run)

    # A resumed session already has its conversation, so it gets no
    # opening message. The opening message goes first: --add-dir takes
    # any number of directories, so a prompt after it would be read as
    # another one.
    argv = [prog]
    if session_args[:1] != ["--resume"]:
        argv.append(launch.opening)
    argv += session_args + ["--append-system-prompt", system_prompt, "--name", launch.name]
    if os.path.realpath(workdir) != os.path.realpath(org_dir):
        argv += ["--add-dir", org_dir]
    argv += sys.argv[1:]

    if dry_run:
        print(f"cwd: {workdir}")
        print("argv:", json.dumps([a for a in argv if a != system_prompt], indent=2))
        print("--- system prompt ---")
        print(system_prompt)
        return

    sys.exit(run(argv, workdir))


if __name__ == "__main__":
    main()
