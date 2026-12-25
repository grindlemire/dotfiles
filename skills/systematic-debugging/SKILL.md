---
name: systematic-debugging
description: Use when encountering any bug, test failure, or unexpected behavior, before proposing fixes
---

# Systematic Debugging

Find the root cause, then fix it there. A fix you can't explain is a guess.

1. **Reproduce.** Read the whole error and get the failure to happen on
   demand. If it won't, collect more evidence before changing code.
2. **Locate.** Check what changed recently, and compare with similar code
   that works. When several components are involved, log what enters and
   leaves each one, run once, and let the output show which one breaks.
   Trace a bad value back to where it was created:
   [root-cause-tracing.md](root-cause-tracing.md).
3. **Test one hypothesis.** State it as "X causes this because Y", then make
   the smallest change that could prove it wrong. If it is wrong, undo that
   change before trying the next.
4. **Fix at the source**, starting with a failing test (the
   `test-driven-development` skill). Confirm the original symptom is gone.

**After three failed fixes, stop.** The design is the likely problem. Tell
the user what each attempt showed and discuss it before a fourth.

**If the cause is outside the code** (timing, network, a vendor), say what
you ruled out, then handle it with a retry, a timeout or a clear error.

A bug that arrives as a GitHub issue or a pasted report goes through the
`triage` skill.

Reach for these when they fit:

- [condition-based-waiting.md](condition-based-waiting.md): a flaky test
  that sleeps for a fixed time.
- [defense-in-depth.md](defense-in-depth.md): bad data that could get in by
  more than one path.
- `find-polluter.sh`: a test that leaves files or state behind for others.
