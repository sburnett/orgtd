"""Shared code for the scripts that start a coding agent seeded with the
org entry you're on: claude_entry.py (Claude Code) and agy_entry.py
(Antigravity CLI). Not meant to be run on its own.

Each of those scripts is run by orgtd's :run with context = true (see
README's "Passing context to a command"). This module reads that
context, builds the system prompt describing the entry or entries,
picks the directory to start in (from PROJECT_DIR), and handles the
session ID property saved on the entry and the lock that keeps one
session from being opened twice. See claude_entry.py's header for how
all of that behaves.
"""

import fcntl
import json
import os
import re
import signal
import subprocess
import sys
import tempfile
import uuid
from typing import NoReturn

DIR_PROPERTY = "PROJECT_DIR"

# Caps on how much of your notes goes into the system prompt, so one huge
# subtree can't crowd out everything else.
MAX_SUBTREE_CHARS = 30_000
MAX_ANCESTOR_BODY_CHARS = 4_000

HEADLINE_RE = re.compile(r"^(\*+)\s")
PROPERTY_RE = re.compile(r"^\s*:([^:\s]+):\s*(.*?)\s*$")

OPENING_ONE = (
    "I'd like to start working on the org entry described in your system "
    "prompt. Summarize the task in a sentence or two, mention anything in "
    "its notes or context that looks important, and propose a first step. "
    "Don't make any changes yet."
)
OPENING_MANY = (
    "I'd like to start working on the {n} org entries described in your "
    "system prompt. Summarize them briefly, note how they relate, and "
    "propose where to begin. Don't make any changes yet."
)


def script_name():
    """The running script's name, e.g. "claude_entry", for messages and
    lock directories."""
    return os.path.splitext(os.path.basename(sys.argv[0]))[0]


def fail(message) -> NoReturn:
    """Report message and exit. orgtd has handed over the terminal, so
    wait for Enter first: otherwise the message would vanish as soon as
    orgtd redraws."""
    print(f"{script_name()}: {message}", file=sys.stderr)
    if sys.stdin.isatty():
        try:
            input("Press Enter to return to orgtd.")
        except EOFError:
            pass
    sys.exit(1)


def headline_level(line):
    m = HEADLINE_RE.match(line)
    return len(m.group(1)) if m else 0


def own_text_end(lines, start):
    """Index just past the entry starting at lines[start]: its headline,
    planning, drawers and body, but not its children."""
    i = start + 1
    while i < len(lines) and not headline_level(lines[i]):
        i += 1
    return i


def subtree_end(lines, start):
    """Index just past the entry starting at lines[start] and everything
    nested under it."""
    level = headline_level(lines[start])
    i = start + 1
    while i < len(lines):
        lv = headline_level(lines[i])
        if lv and lv <= level:
            break
        i += 1
    return i


def properties(text_lines):
    """The property drawer of an entry's own text, keys uppercased (org
    property names are case-insensitive)."""
    props, inside = {}, False
    for line in text_lines:
        s = line.strip()
        if s.upper() == ":PROPERTIES:":
            inside = True
        elif s.upper() == ":END:" and inside:
            break
        elif inside:
            m = PROPERTY_RE.match(line)
            if m:
                props[m.group(1).upper()] = m.group(2)
    return props


def body(text_lines):
    """An entry's own body: its text minus the headline, planning line
    and property drawer."""
    out, inside = [], False
    for line in text_lines[1:]:
        s = line.strip()
        if s.upper() == ":PROPERTIES:":
            inside = True
            continue
        if inside:
            if s.upper() == ":END:":
                inside = False
            continue
        if re.match(r"^(SCHEDULED|DEADLINE|CLOSED):", s):
            continue
        out.append(line)
    return "\n".join(out).strip()


def drawer_span(lines, start, end):
    """The indices of the :PROPERTIES: and :END: lines of the entry
    whose own text is lines[start:end], or None if it has no drawer."""
    begin = None
    for i in range(start + 1, end):
        s = lines[i].strip().upper()
        if begin is None and s == ":PROPERTIES:":
            begin = i
        elif begin is not None and s == ":END:":
            return begin, i
    return None


def set_property(lines, start, name, value):
    """Set property name to value in the drawer of the entry at
    lines[start], in place. False if the entry has no drawer."""
    span = drawer_span(lines, start, own_text_end(lines, start))
    if span is None:
        return False
    begin, end = span
    for i in range(begin + 1, end):
        m = PROPERTY_RE.match(lines[i])
        if m and m.group(1).upper() == name.upper():
            indent = lines[i][: len(lines[i]) - len(lines[i].lstrip())]
            lines[i] = f"{indent}:{m.group(1)}: {value}"
            return True
    indent_from = lines[begin + 1] if begin + 1 < end else lines[begin]
    indent = indent_from[: len(indent_from) - len(indent_from.lstrip())]
    lines.insert(end, f"{indent}:{name}: {value}")
    return True


def valid_session_id(text):
    """text as a canonical session ID (a UUID), or "" if it isn't one."""
    try:
        return str(uuid.UUID(text.strip()))
    except ValueError:
        return ""


def lock_session(session_id):
    """Mark session_id as running in this process until it exits, by
    taking a flock(2) on a file named after it, in a directory of the
    running script's own. Returns the lock's file descriptor and None,
    or None and the holder's pid (as text, maybe empty) if another
    process already holds it. Lock files are left in place: removing one
    would race with another process opening it."""
    lock_dir = os.path.join(tempfile.gettempdir(), f"{script_name()}-{os.getuid()}")
    os.makedirs(lock_dir, mode=0o700, exist_ok=True)
    fd = os.open(os.path.join(lock_dir, session_id + ".lock"), os.O_RDWR | os.O_CREAT, 0o600)
    try:
        fcntl.flock(fd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        holder = os.read(fd, 32).decode(errors="replace").strip()
        os.close(fd)
        return None, holder
    os.ftruncate(fd, 0)
    os.write(fd, str(os.getpid()).encode())
    return fd, None


def clip(text, limit):
    if len(text) <= limit:
        return text
    return text[:limit] + f"\n[... truncated; {len(text) - limit} more characters in the file]"


class FileCache:
    def __init__(self):
        self.files = {}

    def lines(self, path):
        if path not in self.files:
            try:
                with open(path, encoding="utf-8") as f:
                    self.files[path] = f.read().split("\n")
            except OSError:
                self.files[path] = None
        return self.files[path]

    def headline_index(self, path, line):
        """The 0-based index of the headline orgtd said is on 1-based
        line, or None if the file doesn't have one there (it changed, or
        couldn't be read)."""
        lines = self.lines(path)
        if not lines or not (1 <= line <= len(lines)):
            return None
        i = line - 1
        return i if headline_level(lines[i]) else None


def describe_entry(entry, cache):
    """The system-prompt section for one entry, and its PROJECT_DIR
    (from the entry or its nearest ancestor that has one), or None."""
    path = entry["file"]
    lines = cache.lines(path)
    idx = cache.headline_index(path, entry["line"])

    parts = [
        f"## {' / '.join(entry['outline_path'])}",
        f"File: {path}, line {entry['line']}",
    ]

    # Ancestors, outermost first, with their own notes.
    project_dir = None
    ancestor_parts = []
    for a in entry["ancestors"]:
        a_idx = cache.headline_index(path, a["line"])
        if a_idx is None:
            ancestor_parts.append(f"- {'*' * a['level']} {a['title']}")
            continue
        own = lines[a_idx:own_text_end(lines, a_idx)]
        project_dir = properties(own).get(DIR_PROPERTY, project_dir)
        text = body(own)
        ancestor_parts.append(f"- {lines[a_idx].strip()}")
        if text:
            ancestor_parts.append(clip(text, MAX_ANCESTOR_BODY_CHARS))
    if ancestor_parts:
        parts += ["", "### Ancestor headings, outermost first", *ancestor_parts]

    if entry["properties"].get(DIR_PROPERTY):
        project_dir = entry["properties"][DIR_PROPERTY]

    # The entry and everything under it, straight from the file; orgtd's
    # rendering of the entry alone if the file doesn't match.
    if idx is not None:
        subtree = "\n".join(lines[idx:subtree_end(lines, idx)]).rstrip()
        parts += ["", "### The entry, with everything nested under it", "```org", clip(subtree, MAX_SUBTREE_CHARS), "```"]
    else:
        parts += ["", "### The entry", "```org", entry["raw"].rstrip(), "```"]

    return "\n".join(parts), project_dir


def resolve_dir(raw, org_dir):
    path = os.path.expanduser(raw.strip())
    if not os.path.isabs(path):
        path = os.path.join(org_dir, path)
    return os.path.normpath(path)


class Launch:
    """Everything about the entries orgtd passed that doesn't depend on
    which agent is being started: see prepare."""

    def __init__(self, entries, org_dir, cache, workdir, system_prompt, opening, name):
        self.entries = entries
        self.org_dir = org_dir
        self.cache = cache
        self.workdir = workdir
        self.system_prompt = system_prompt
        self.opening = opening
        self.name = name

    def saved_session(self, prop):
        """The valid session ID in the prop property of the single entry
        being launched, or "" if there's none (or several entries). The
        file is read afresh rather than trusting orgtd's copy of the
        properties, as long as the entry is still where orgtd said."""
        if len(self.entries) != 1:
            return ""
        e = self.entries[0]
        idx = self.cache.headline_index(e["file"], e["line"])
        if idx is not None:
            lines = self.cache.lines(e["file"])
            saved = properties(lines[idx:own_text_end(lines, idx)]).get(prop, "")
        else:
            saved = e["properties"].get(prop, "")
        return valid_session_id(saved)

    def save_session(self, prop, session_id, dry_run):
        """Save session_id in the prop property of the single entry being
        launched, if it's still where orgtd said and has a property
        drawer. With dry_run, just say what would be saved."""
        if len(self.entries) != 1:
            return
        e = self.entries[0]
        path, line = e["file"], e["line"]
        lines = self.cache.lines(path)
        idx = self.cache.headline_index(path, line)
        if idx is None or not set_property(lines, idx, prop, session_id):
            return
        if dry_run:
            print(f"would set {prop} to {session_id} in {path}, line {line}")
            return
        try:
            with open(path, "w", encoding="utf-8") as f:
                f.write("\n".join(lines))
        except OSError as err:
            fail(f"saving the session ID to {path}: {err}")


def prepare():
    """Read orgtd's context and work out what to launch: the system
    prompt, the opening message, a name for the session and the
    directory to start in. Exits with a message if there's no context
    or no entry."""
    ctx_path = os.environ.get("ORGTD_CONTEXT")
    if not ctx_path:
        fail("no $ORGTD_CONTEXT; run this from orgtd with :run, from a [[commands]] entry with context = true")
    try:
        with open(ctx_path, encoding="utf-8") as f:
            ctx = json.load(f)
    except (OSError, ValueError) as e:
        fail(f"reading {ctx_path}: {e}")

    entries = ctx.get("entries") or []
    if not entries:
        fail("no entry under the cursor; move to an entry (or select some with V) and :run again")

    org_dir = ctx["dir"]
    cache = FileCache()
    sections, project_dir = [], None
    for e in entries:
        text, d = describe_entry(e, cache)
        sections.append(text)
        if project_dir is None and d:
            project_dir = d

    workdir = org_dir
    note = ""
    if project_dir:
        candidate = resolve_dir(project_dir, org_dir)
        if os.path.isdir(candidate):
            workdir = candidate
        else:
            note = f"\n(The entry's {DIR_PROPERTY}, {candidate}, doesn't exist, so this session started in the org directory instead.)\n"

    what = "an org-mode entry" if len(entries) == 1 else f"{len(entries)} org-mode entries"
    system_prompt = f"""\
# Task context from orgtd

The user started this session from orgtd, their org-mode task manager, \
to work on {what} from their notes. Treat the entry as the task at hand. \
Its notes, sub-entries and the ancestor headings above it are background \
the user wrote for themselves: terse, possibly out of date, and \
sometimes mixed with unrelated items.

Their org files are in {org_dir}. If asked to update an entry (mark it \
done, add a note, record progress), edit its file directly: the line \
numbers below are as of the start of this session, so re-read the file \
before editing. orgtd saved every file before starting this session and \
reloads whatever changed when it ends.
{note}
{chr(10).join(sections)}
"""

    opening = OPENING_ONE if len(entries) == 1 else OPENING_MANY.format(n=len(entries))
    name = entries[0]["title"] if len(entries) == 1 else f"{entries[0]['title']} (+{len(entries) - 1} more)"
    return Launch(entries, org_dir, cache, workdir, system_prompt, opening, name)


def run(argv, workdir, env=None):
    """Run argv in workdir and wait for it, returning its exit status as
    a shell would report it.

    It runs as a child rather than being exec'd, so a session lock stays
    with this process: an exec'd agent would pass the descriptor on to
    whatever it starts, and a background process outliving it would keep
    the session locked."""
    os.chdir(workdir)
    try:
        child = subprocess.Popen(argv, env=env)
    except OSError as e:
        fail(f"running {argv[0]}: {e}")
    # Ctrl-C and Ctrl-\ are meant for the agent, which gets them too,
    # being in the terminal's foreground process group; this process just
    # waits.
    signal.signal(signal.SIGINT, signal.SIG_IGN)
    signal.signal(signal.SIGQUIT, signal.SIG_IGN)
    code = child.wait()
    return 128 - code if code < 0 else code
