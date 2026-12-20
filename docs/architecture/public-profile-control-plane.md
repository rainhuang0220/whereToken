# Public profile control plane

The public page stays at `https://rainhuang0220.github.io/whereToken/profile/`.
That URL is a static shell. Ordinary token changes do not need a new Pages
deployment, and choosing a palette does not publish anything.

## Authority

| State | Authority | What a visitor sees |
| --- | --- | --- |
| Usage | Hosted public projection, replaced after a successful sanitized snapshot PUT | The shell's committed `profile.json` until a newer valid projection arrives |
| Palette | Hosted presentation (`cobalt`, `magenta`, `newsprint`) | The shell's `presentation.json` until the projection arrives |
| GitHub profile README | A materialized copy of the two preview SVGs plus three cache-keyed URLs | A static image. It cannot run JavaScript |

`snapshot_id` remains the usage identity. A palette change does not alter it.
The preview asset revision is a separate hash of the light SVG, the dark SVG,
and the palette.

The committed `public-profile/` bundle is the fallback. The scheduled
`profile-freshness` GitHub Actions job regenerates it **only** from the hosted
public API snapshot whose identity, owner-local date and exact total match
an independently verified GitHub README wall. This repository artifact is a
point-in-time fallback, not a live database. The browser accepts only the
GitHub-verified hosted revision, so unverified projections cannot make the
README and interactive page disagree.

## Freshness

The public page can change only after a sanitized snapshot is accepted.
A successful private comparison says nothing about public freshness.

| Action | Private daily aggregates | Sanitized public snapshot |
| --- | --- | --- |
| Report, `scan`, local dashboard including refresh | No upload | No upload |
| Default approved `login` or explicit `sync` | Upload a full batch | Attempt a PUT after private success |
| `login --no-sync` | Pair only | No upload |
| `sync auto` task | Compare saved records and reconcile verified changes | No upload |
| `profile refresh` or its authorized watch | No upload | Attempt a PUT |

Opening `serve` no longer starts the former 15-minute full-sync loop.
The [private sync task](../hosted-reconciliation.md#automatic-private-checks)
runs independently of a dashboard session. Neither its 30-minute schedule
nor `sync auto on` enables publishing. A public PUT can fail after the
private batch succeeded. Inspect the two outcomes separately.

The bare `wheretoken profile refresh` performs one explicit PUT even with the
watch disabled. `profile refresh on` writes its switch and, on macOS, installs
a user launchd agent for `profile refresh watch --quiet`. A failed bootstrap
leaves the switch on. `off` disables the switch and uninstalls that agent.
Linux and Windows can run the public watch in the foreground.

The watch reads its switch on every wake, including the first, and exits
when disabled. It wakes hourly or at the next owner-local midnight, whichever
comes first. An hourly health agent runs `profile refresh repair` without a
scan. A powered-off Mac catches up at the next watch wake or graphical
login. An SSH-only session may show `scheduler=dead`. Both `status` and
`doctor` exit non-zero for a dead scheduler or a blocked result.

The GitHub wall watermark is the last publication whose README and both preview SVGs were read back and matched. That verified snapshot id, raw total, owner-local date, and publication instant are not the same thing as the latest accepted hosted projection. A missing verified total stays unknown and is not treated as zero. A strictly later owner-local calendar date publishes immediately (subject to non-regression). Same-day usage growth publishes after a raw 0.01M increase below 1B or raw 0.01B increase at/above 1B, except changes arriving in the final four owner-local hours before midnight, which are merged with the daily rollover. A measured day that becomes active publishes immediately, including inside that window. The README and both previews are one fast-forward commit. Commit attribution uses the linked account's GitHub noreply address only after that account runs `wheretoken profile refresh attribute-on`. Other accounts stay bot-authored. A smaller total is blocked. A failed publish remains pending and retries about hourly independently of the growth threshold. The watch checks about every hour and also wakes at the next owner-local midnight.

An offline scan does not replace the hosted projection. A snapshot whose public
status is `unavailable` does not replace it either. The inner snapshot keeps
`live_sync: false` because it is still a point-in-time sanitized document. The
API envelope around it says `near_real_time`.

The page shows `updated X min ago` and one of:

- `hosted` — a newer valid envelope replaced the fallback
- `committed snapshot` — only the static shell is loaded
- `hosted unavailable · committed snapshot` — the request failed or the envelope was rejected

## Public API

`GET /api/v1/public-profile/{login}`

The body is a `wheretoken.public-profile-live` envelope, schema version 1:

- `freshness.mode = near_real_time`
- `freshness.source = hosted`
- `freshness.updated_at`
- `data_revision` (the snapshot id)
- `presentation_revision` and `asset_revision`
- `presentation`
- `snapshot` — the existing public-profile document
- `owner.github_login`

It does not include prompts, paths, device tokens, credentials, job state, or
repository names. `PUT /api/v1/sync/public-profile` accepts a snapshot only
from the paired device bearer. The server runs the existing validator and
rejects private strings before storing the re-marshaled document.

Preview bytes for the interactive page are also available at:

- `GET /api/v1/public-profile/{login}/preview-light.svg`
- `GET /api/v1/public-profile/{login}/preview-dark.svg`

The GitHub README does not use those URLs.

## README materialization

The README cannot execute JavaScript, so it remains a static SVG. Generated
`preview-light.svg` and `preview-dark.svg` are committed in the profile
repository at `wheretoken/`, and the three existing preview references are
rewritten to:

`https://raw.githubusercontent.com/<owner>/<repo>/<branch>/wheretoken/preview-*.svg?v=<snapshot hex>-<asset hex>`

GitHub Camo caches by the full URL. The content-derived query is what changes
the image. `Cache-Control` is not treated as invalidation.

The hosted README publisher does not write the product repository. Separately, the scheduled GitHub Actions freshness workflow updates only the sanitized product repository `public-profile/` fallback after independent wall verification. `wheretoken profile publish` remains
the local fallback for an offline or unrecovered owner.

The first README write does not wait for a theme publish. It uses the
verified palette when one exists, and newsprint otherwise. Accepting a
snapshot stores the projection even if the GitHub write fails. A failed
README does not roll back that projection, and a rejected projection does
not change a README that already applied. The hosted process retries a
failed README without a new client PUT. `desired_snapshot_id` is stored
when the projection is accepted. The applied snapshot id, cache key, and
`applied_at` are stored only after GitHub read-back succeeds.

Automatic GitHub publication uses one rule, `DecidePublication`, on every entry point:

- a strictly later owner-local date publishes immediately, including zero token growth
- otherwise raw growth relative to the verified wall must be at least 10,000 tokens below 1B or 10,000,000 tokens at/above 1B; do not compare rounded visible labels
- from 20:00 (inclusive) to local midnight, hold qualifying same-day growth for the rollover; the client may upload the desired projection once without publishing an intermediate README
- an explicit palette change still publishes immediately; it is separate from usage-triggered refreshes

An earlier date, an empty date, and an invalid date do not publish. A missing verified total is not zero. A failed apply keeps the newest desired snapshot and retries that one snapshot, not every intermediate PUT. A remote conflict leaves the projection in place, does not mark the README verified, and does not report the theme as published. Theme publish still promotes the palette only after GitHub verifies the files.

A palette confirmation ignores that wait. Publishing the palette that is
already on the README returns `ALREADY_PUBLISHED` and does not create a commit.
If the README write fails after the hosted palette is saved, the job stays
`partial_failure` or `conflict` and a retry reads the remote files again. It
does not reuse a stale blob SHA and it does not force-push.

## Owner publish

GitHub OAuth still identifies the person and still discards the GitHub access
token. It requests no `repo` scope. The static page receives a one-time code
in the URL fragment, exchanges it for an opaque `wtp_1.` session, and keeps
that session in `sessionStorage` for the tab. It is not a GitHub token and it
is not stored in `localStorage`.

Repository writes use a GitHub App installation token on the server. The
browser sends only `{ "palette": "cobalt|magenta|newsprint", "confirm": true }`
plus `Authorization` and `X-CSRF-Token`. A body that includes `path`, `repo`,
or `branch` is rejected. The server writes only:

- `rainhuang0220/rainhuang0220` (the configured profile repository)
- branch `main`
- `README.md`
- `wheretoken/preview-light.svg`
- `wheretoken/preview-dark.svg`

The signed-in login must match both the URL owner and the repository owner.
Expected blob SHAs come from a read immediately before the write. A mismatch
is a conflict, not an overwrite.

Requested GitHub App permissions:

- Metadata: read
- Contents: read and write

Actions, Administration, and the product repository are not required for this
path. The app is not installed by this change.

## Local fallback

`wheretoken profile publish` and My Token on `127.0.0.1` still perform the
v0.7.4 two-repository publish. The public page links to that computer as
`本机发布`. Directly under the palette, the public page shows
`登录并发布到 GitHub 主页` before a profile session and
`发布到 GitHub 主页` for the signed-in owner. Choosing a color only previews
it (`预览中`). Confirmation stays on that page: `将 Cobalt 应用到 github.com/<login>`,
then `正在发布…` and `已发布`.

Visitors who are not the owner keep preview-only theme switching. An owner
session sees the published palette and the apply button. Job state is not
part of the public GET.
