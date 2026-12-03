"""Hardware destination steps (hardware.feature)."""

import json

from behave import then

import chairlift_atspi as atspi

UBLUE_HELPER = "/usr/bin/chairlift-helper"
# internal/pkexec.Command pins the image's own copy; a bare name would let $PATH shadow it.
PKEXEC = "/usr/bin/pkexec"


def _journal(context):
    try:
        with open(context.journal_path, encoding="utf-8") as handle:
            return [json.loads(line) for line in handle if line.strip()]
    except FileNotFoundError:
        return []


@then('"{title}" is not in the sidebar')
def step_not_in_sidebar(context, title):
    def gone():
        titles = [atspi.label_text(r) for r in atspi.sidebar_rows(context.app)]
        return titles and title not in titles

    assert atspi.poll(gone), f"{title!r} unexpectedly appeared in sidebar"


@then('the action journal recorded "{action}" as a dry run of the fixed helper')
def step_journal_recorded_fixed_helper(context, action):
    entries = atspi.poll(lambda: [e for e in _journal(context) if e.get("action") == action])
    assert entries, f"journal never recorded {action!r}; journal is {_journal(context)}"
    entry = entries[0]
    assert entry.get("suppressed") == "dry-run", f"{action} was not suppressed as dry-run: {entry}"
    want = [PKEXEC, UBLUE_HELPER, action, "--dry-run"]
    assert entry.get("would_run") == want, f"journalled argv {entry.get('would_run')} != {want}"
