# ARTEX SDK integration

This patch branch is based on upstream `v0.4.3`, commit
`320ae32989da97dd91469bb89164cbfe87d83d5d`. Upstream source, tests, examples,
and attribution are retained; only the integration changes below are applied.

The module path and all internal imports are `github.com/7sen1ot/Norma`.
Consumers require a fixed version of this module directly; no compatibility
`replace` directive or local source copy is needed. Do not depend on a moving
branch or modify the module cache.

## Changes

- `tool/prepare.go` adds optional `InputPreparer` and shared argument preparation.
- `tool/tool.go` exposes the optional callback and preserves original input.
- `harness/streaming.go` prepares input before concurrency classification.
- `harness/tools.go` prepares input before permission checks and rechecks rewrites.
- `tool/deferred.go` applies the target tool's preparation and permission rules.
- `permission/permission.go` preserves rewrites from explicit tool-level Allow
  decisions on shortcut allows. Deny priority and approval requirements stay intact.
- `harness/rawinput_test.go` adapts its existing helper to the concurrency-check
  argument; the test assertions are unchanged.

Tools without the optional capability retain schema validation and `RawInput`
behavior. Permission and hook rewrites must stabilize within a bounded number of
checks before execution. Deferred invocations remain conservatively serialized.

When upgrading, retain these changes or use an upstream version with equivalent
behavior. Keep the original upstream tests and examples when carrying the patch.
