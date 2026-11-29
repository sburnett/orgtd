#!/usr/bin/env python3
"""Start an Antigravity CLI (agy) session seeded with the org entry
you're on — the same as claude_entry.py does for Claude Code, and
behaving the same way except where noted here.

Meant to be run by orgtd's :run with context = true (see README's
"Passing context to a command"):

    [[commands]]
    name = "agy"
    command = "~/git/orgtd/scripts/agy_entry.py"
    context = true

Then ":run agy" on an entry (or on a visual selection) opens agy with
the entry as context: the entry itself, everything under it, and each
ancestor heading's own notes. agy opens by summarizing the task and
proposing a first step. Anything after the command name is passed on to
agy, e.g. ":run agy --model pro". It starts in the entry's PROJECT_DIR,
just as claude_entry.py does, with the org directory added to the
workspace (--add-dir).

It runs "agy" from your PATH. To run another binary, give its path or
name with --agy-bin, before any arguments meant for agy (so in the
command itself, since those typed after ":run agy" come after it):

    command = "~/git/orgtd/scripts/agy_entry.py --agy-bin ~/bin/agy"

A leading "~" in it is expanded.

One-time setup: a global hook
-----------------------------
agy has no flag for extra system-prompt text, nor one to choose a new
conversation's ID, so this script relies on a hook to do both. Add this
to ~/.gemini/config/hooks.json (merging the "orgtd" key into the file
if you already have one), with the path to your checkout:

    {
      "orgtd": {
        "PreInvocation": [
          {
            "type": "command",
            "command": "~/git/orgtd/scripts/agy_entry_hook.sh",
            "timeout": 10
          }
        ]
      }
    }

agy runs PreInvocation hooks before every model call in every session,
but agy_entry_hook.sh is a few lines of sh that exit straight away
unless this script started the session, so other sessions don't notice
it. When this script did, the hook injects the entry's context into the
conversation as a system message — once, on the first model call after
launch — and reports the conversation's ID back. agy_entry.py refuses to
start until it finds the hook in that file (or in an .agents/hooks.json
above PROJECT_DIR); set AGY_ENTRY_NO_HOOK_CHECK to skip that check, if
you've installed it some other way, e.g. in a plugin.

Sessions
--------
The conversation's ID is saved in an AGY_SESSION property on the entry
when agy exits, and the next ":run agy" there resumes it
(--conversation). The entry's context is injected again with your
first message after resuming, refreshed from your notes as they are
now. Differences from claude_entry.py:

- The ID is only known once the conversation's first model call has
  happened, so it's saved when agy exits rather than before it starts;
  quitting a new session before anything is sent saves nothing. Until
  then, the session isn't locked either: two ":run agy" on the same
  entry at once start two conversations, and whichever exits last is
  the one saved.
- agy keeps conversations globally rather than per directory, so
  changing an entry's PROJECT_DIR doesn't start a new one.
- agy has no flag to name a conversation, so a new one's opening
  message starts with the entry's title instead. The title agy
  generates for the conversation may still not mention the entry.

agy asks whether to trust a folder the first time it's used as a
workspace, and doesn't load hooks until you have; if the entry's context
didn't make it into a session started in a new folder, quit and run it
again.

Environment:
    AGY_ENTRY_BIN            program to run instead of "agy", unless
                             --agy-bin gives one
    AGY_ENTRY_DRY_RUN        if set, print the directory, arguments and
                             context instead of starting agy
    AGY_ENTRY_NO_HOOK_CHECK  if set, don't check that the hook is installed
    AGY_ENTRY_DATA_DIR       agy's data directory, where it keeps its
                             conversations (default
                             ~/.gemini/antigravity-cli)
"""

import json
import os
import shutil
import sys
import tempfile

from orgtd_entry import fail, lock_session, prepare, run, valid_session_id

SESSION_PROPERTY = "AGY_SESSION"

# How this script and the hook talk: the path of a file holding the text
# to inject, which the hook removes once it has, and the path the hook
# writes the conversation's ID to.
CONTEXT_ENV = "AGY_ENTRY_CONTEXT"
SESSION_FILE_ENV = "AGY_ENTRY_SESSION_FILE"

HOOK_SCRIPT = "agy_entry_hook.sh"

RESUMED_PREFIX = (
    "The user has reopened this conversation from orgtd. Below is the task "
    "context again, refreshed from their notes as they are now; it "
    "supersedes any earlier copy in this conversation.\n\n"
)


def data_dir():
    return os.environ.get("AGY_ENTRY_DATA_DIR") or os.path.expanduser("~/.gemini/antigravity-cli")


def conversation_exists(session_id):
    """Whether agy still has a conversation with this ID. Resuming one
    it doesn't have would quietly start a new one instead."""
    return os.path.isfile(os.path.join(data_dir(), "conversations", session_id + ".db"))


def hook_files(workdir):
    """Every hooks.json agy would load for a session in workdir: the
    global one, and any in a customization directory of workdir or one
    of its ancestors."""
    yield os.path.expanduser("~/.gemini/config/hooks.json")
    d = os.path.realpath(workdir)
    while True:
        for sub in (".agents", ".agent", "_agents", "_agent"):
            yield os.path.join(d, sub, "hooks.json")
        parent = os.path.dirname(d)
        if parent == d:
            return
        d = parent


def hook_installed(workdir):
    for path in hook_files(workdir):
        try:
            with open(path, encoding="utf-8") as f:
                if HOOK_SCRIPT in f.read():
                    return True
        except OSError:
            pass
    return False


def hook_setup_message():
    script = os.path.join(os.path.dirname(os.path.abspath(__file__)), HOOK_SCRIPT)
    snippet = json.dumps(
        {"orgtd": {"PreInvocation": [{"type": "command", "command": script, "timeout": 10}]}},
        indent=2,
    )
    return (
        "agy's orgtd hook isn't installed, so agy wouldn't get the entry's context.\n"
        "Add this to ~/.gemini/config/hooks.json (merging the \"orgtd\" key into the\n"
        "file if it already has others), then :run agy again:\n\n"
        f"{snippet}\n\n"
        "See the header of agy_entry.py for what it does. Set AGY_ENTRY_NO_HOOK_CHECK\n"
        "if you've installed it some other way."
    )


def hook():
    """The PreInvocation hook, run by agy_entry_hook.sh only when the
    session was started by this script: inject the context file's text
    as a system message, unless another invocation already has, and
    write the conversation's ID where this script will look for it.
    Prints the hook's JSON reply; any failure just injects nothing,
    rather than getting in the way of the session."""
    reply = {}
    try:
        payload = json.load(sys.stdin)
        path = os.environ.get(CONTEXT_ENV, "")
        # Claim the file by renaming it, so of two invocations racing
        # for it (a subagent's, say) only one injects it.
        claimed = f"{path}.{os.getpid()}"
        os.rename(path, claimed)
        with open(claimed, encoding="utf-8") as f:
            text = f.read()
        os.remove(claimed)
        reply = {"injectSteps": [{"systemMessage": {"systemMessage": text}}]}
        conversation = valid_session_id(str(payload.get("conversationId", "")))
        session_file = os.environ.get(SESSION_FILE_ENV, "")
        if conversation and session_file:
            with open(session_file, "w", encoding="utf-8") as f:
                f.write(conversation)
    except Exception as e:  # noqa: BLE001 — never break the session
        print(f"agy_entry hook: {e}", file=sys.stderr)
    print(json.dumps(reply))


def take_bin_option(args):
    """The binary named by a leading --agy-bin PATH (or --agy-bin=PATH)
    in args, or None, and the rest of args, which go to agy."""
    if args[:1] == ["--agy-bin"]:
        if len(args) < 2 or not args[1]:
            fail("--agy-bin needs the path or name of the agy binary")
        return os.path.expanduser(args[1]), args[2:]
    if args and args[0].startswith("--agy-bin="):
        value = args[0].split("=", 1)[1]
        if not value:
            fail("--agy-bin needs the path or name of the agy binary")
        return os.path.expanduser(value), args[1:]
    return None, args


def main():
    if sys.argv[1:] == ["--hook"]:
        hook()
        return

    prog, agy_args = take_bin_option(sys.argv[1:])
    prog = prog or os.environ.get("AGY_ENTRY_BIN") or "agy"

    launch = prepare()
    workdir, org_dir = launch.workdir, launch.org_dir
    dry_run = bool(os.environ.get("AGY_ENTRY_DRY_RUN"))

    if not dry_run and not os.environ.get("AGY_ENTRY_NO_HOOK_CHECK") and not hook_installed(workdir):
        fail(hook_setup_message())

    # Resume the entry's saved conversation if agy still has it. Only
    # for a single entry: one session ID on several entries would be
    # confusing.
    saved = launch.saved_session(SESSION_PROPERTY)
    lock = None
    if saved:
        lock, holder = lock_session(saved)
        if lock is None:
            by = f" (by agy_entry, pid {holder})" if holder else ""
            fail(f"this entry's agy conversation {saved} is already open elsewhere{by}; carry on there, or quit it first")
        if not conversation_exists(saved):
            os.close(lock)
            lock, saved = None, ""

    context = launch.system_prompt
    argv = [prog]
    if saved:
        # A resumed conversation already has its opening; the refreshed
        # context goes in with the user's next message.
        argv += ["--conversation", saved]
        context = RESUMED_PREFIX + context
    else:
        argv += ["-i", f"{launch.name}: {launch.opening}"]
    if os.path.realpath(workdir) != os.path.realpath(org_dir):
        argv += ["--add-dir", org_dir]
    argv += agy_args

    if dry_run:
        print(f"cwd: {workdir}")
        print("argv:", json.dumps(argv, indent=2))
        print("--- context injected by the hook ---")
        print(context)
        return

    # A private directory (mkdtemp makes it 0700) for the context file
    # and the hook's reply.
    tmp = tempfile.mkdtemp(prefix="agy_entry-")
    try:
        context_file = os.path.join(tmp, "context.md")
        session_file = os.path.join(tmp, "conversation-id")
        with open(context_file, "w", encoding="utf-8") as f:
            f.write(context)
        env = dict(os.environ, **{CONTEXT_ENV: context_file, SESSION_FILE_ENV: session_file})
        code = run(argv, workdir, env)

        try:
            with open(session_file, encoding="utf-8") as f:
                conversation = valid_session_id(f.read())
        except OSError:
            conversation = ""
        if conversation and conversation != saved:
            launch.save_session(SESSION_PROPERTY, conversation, dry_run=False)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)
    sys.exit(code)


if __name__ == "__main__":
    main()
