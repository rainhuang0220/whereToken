# Public profile browser regression

The 2026-12-19 UTC run used the demo snapshot and embedded assets over a
local HTTP fixture. It covered the public profile and embedded dashboard
with one Playwright worker. Hosted responses were simulated.

The host ran macOS 26.5 on arm64, Node.js 25.6.0 and Playwright 1.55.0.
The bundled browsers were Chromium headless shell 140.0.7339.16 (1187),
Firefox 141.0 (1490) and WebKit 26.0 (2203). Each browser ran 58 tests.

| Full suite | Passed | Failed | Skipped | Playwright duration |
| --- | ---: | ---: | ---: | ---: |
| Before the test change, `d5e15ae` | 173 | 1 | 0 | 521.47 s |
| With the startup check, `851a4f7` | 174 | 0 | 0 | 432.60 s |

## Earlier timeouts

Three cases had timed out under heavy load. All three passed on the first
full run above and in two additional runs each, with the original limits.
Durations below cover the whole test.

| Test | First full run | Repeat 1 | Repeat 2 |
| --- | ---: | ---: | ---: |
| Chromium, no external runtime requests | 7.921 s | 6.821 s | 5.336 s |
| Firefox, static subpath and snapshot provenance | 11.425 s | 7.070 s | 6.479 s |
| Firefox, range and breakdown tabs | 5.745 s | 7.504 s | 7.313 s |

The Chromium timeout was in the 15-second first-frame check, after requests
for the controller and worker. A separate loaded-host probe reported
SwiftShader rendering and a 5.285-second paper bitmap transfer. The first
frame eventually appeared. Firefox ran out of its 30-second test budget at
different steps, including local navigation and tab interaction. These
observations are consistent with resource contention. They do not identify
a specific Firefox bottleneck or guarantee a latency bound on other hosts.

## WebKit crash

The initial full run failed while creating the page for the small-screen
fallback test, before navigation. The preceding test had scrolled with a
real mouse wheel while the paper worker was blocked, then immediately
reloaded without Worker support.

Running that pair five times reproduced two native WebKit exits with code
139. Two experiments also crashed, once in five runs when waiting for the
WebGL backend and four times in five runs when aborting the download and
checking fallback. All seven matching crash reports showed
`EXC_BAD_ACCESS` in `WebCore::ScrollingTreeScrollingNode::scrollbarVisibilityDidChange`
from the macOS overlay scrollbar hide timer. This identifies the failing
native callback. It does not establish the exact lifetime bug in WebKit.

The test now confirms that interception has started before exercising
controls. It releases the request, waits for the same first-frame or
supported fallback signal used elsewhere, and checks that the 30-day
selection and scroll survive. Only then does it reload without a Worker.
This retains native scrolling, the original timeout limits and the
small-screen test. The pair passed five consecutive runs after the change
(10 tests in 45.9 seconds). The product renderer, browser flags and
system scrollbars are unchanged. The regression check covers scrolling
through startup and the following reload. It cannot rule out a native
WebKit crash during an immediate navigation on another host.

## Reproduce

With the locked dependencies and Playwright browsers installed, run from
the repository root. Use the Linux display setup in the CI workflow on
Linux. The WebKit pair must run in order in the same worker to exercise
the transition.

```sh
cd profile-e2e
npm test
npm test -- --project=chromium --repeat-each=2 --grep 'makes no external runtime request'
npm test -- --project=firefox --repeat-each=2 --grep 'loads the static project subpath|switches every range'
DEBUG=pw:browser npm test -- --project=webkit --repeat-each=5 \
  --grep 'keeps controls usable while worker startup is blocked|degrades gracefully to HTML on small screens'
```

## Release follow-up for v0.7.27

Two more complete macOS runs each passed 173 of 174 cases. Both failed
during creation of the next page. The native reports again show
`EXC_BAD_ACCESS` in `scrollbarVisibilityDidChange` from
`_beginHideOverlayScrollers`. Waiting for the first frame alone does not
prevent that native callback. The small-screen test passed ten times in
isolation and the two-test sequence passed ten times with a cold browser.

Only the blocked-startup document in macOS WebKit now uses the CSS
`scrollbar-width: none` before the wheel action. The test checks that the
style took effect, sends a real wheel event, checks positive scrolling
before and after startup, then reloads without Worker support. The next
document gets the original scrollbar style. The two-test sequence passed
twice with this change. The workaround does not cover overlay scrollbar
painting on that one document. It changes no application styles, browser
launch flags, system preferences, timeouts, retries or other test cases.
