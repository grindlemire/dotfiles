---
name: test-driven-development
description: Use when implementing any feature or bugfix, before writing implementation code
---

# Test-Driven Development

A test you have seen fail for the right reason proves something. A test that
has only ever passed might not test anything.

1. **Red.** Write one test for the next behavior, through the interface a
   caller uses and against real code. Run it. It must fail because the
   behavior is missing, not because of a typo or a setup error.
2. **Green.** Write the simplest code that passes. Run that test and the
   tests around it.
3. **Refactor** with the tests green, then start the next behavior.

A bug fix starts with a test that reproduces the bug.

**Code written before its test:** keep it, write the test, then prove the
test by breaking or stashing the code and watching it fail.

**Skip the test** for generated code, config, copy and throwaway prototypes.
Say so in your report when a behavior change ships with no test.

**How much to run:** the tests for what you touched while iterating, then
whatever the repo's own instructions ask for before landing.

Before adding mocks or test-only helpers, read
[testing-anti-patterns.md](testing-anti-patterns.md).
