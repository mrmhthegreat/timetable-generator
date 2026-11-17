<!-- Thanks for the PR. Please fill in the sections below. -->

## What this changes

<!-- A short paragraph: what does this PR do, and why? Reference the issue
     if there is one (#123). -->

## How to test it

<!-- Steps a reviewer can follow to verify the change. Include a curl
     command, a CSV snippet, or a path to a test file. If there is no
     automated test for the new behaviour, say so and explain why. -->

## Checklist

- [ ] `go test ./...` passes locally.
- [ ] `go vet ./...` is clean.
- [ ] `gofmt -s -l .` produces no output.
- [ ] New exported identifiers have a doc comment.
- [ ] No new third-party dependency, OR the dependency is justified in
      the PR description and `go.sum` is updated.
- [ ] If this changes the JSON API or the database schema, the PR
      description documents the change (and the migration plan for
      schema changes — see ARCHITECTURE.md §Database).
- [ ] The change is additive; no existing public identifier, route, or
      JSON field was removed without a deprecation path.

## Notes for the reviewer

<!-- Anything they should pay attention to: a tricky test, a
     performance trade-off, a place you were unsure about. -->
