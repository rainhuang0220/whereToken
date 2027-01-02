# Release checklist

The **git tag** sets `main.version` in the CLI. GoReleaser names the six
archives by OS and architecture. The release URL carries the version.
`internal/cli/version_consistency_test.go` requires the top `## X.Y.Z —`
heading in `CHANGELOG.md` and the npm wrapper version to match. The source
formula can trail by one release until the new tag tarball is available.
The public download link stays version-free.

Ship `0.7.x` patches. Do not bump the minor or major version unless asked.

## Prepare the candidate

1. Move the unreleased notes under `## X.Y.Z — YYYY-MM-DD (Alpha)` and set
   `npm/package.json` to the same version without the `v` prefix.
2. Set `old_ver` in `scripts/candidate-upgrade.sh` to the latest published
   release and `ver` to the next candidate (for example `0.7.27-rc.1`).
   Update the step name in `.github/workflows/upgrade-candidate.yml`.
3. Check the [Hosted migration order](hosted-reconciliation.md) before
   shipping clients that can review and apply corrections. Upgrade the
   service first. A CLI release does not deploy the service.

## Gates (all green before tagging)

Run from the repository root. For Linux browser tests, use the display
setup in [CI](../.github/workflows/ci.yml).

```bash
go test ./...
go vet ./...
(cd web && npm ci && npm run typecheck && npm test)
(cd npm && WHERETOKEN_SKIP_DOWNLOAD=1 npm test)
(cd profile-paper && npm ci && node --test test/*.test.js && npm run build)
git diff --exit-code -- internal/profilewebembed/static
(cd profile-e2e && npm ci && npx playwright install chromium firefox webkit && npm test)
bash scripts/verify-cli.sh
```

Check all three upgrade jobs on the candidate PR. They verify the
published archive against its release checksum before executing the old
CLI, serve the candidate on loopback, check the fixture report and verify
that a bad checksum leaves the installed candidate intact.

## Cut the release

1. Complete [trusted signing enrollment and protected environments](macos-signing.md)
   and run the credential-free preview before merging release prep into `main`.
2. Tag that commit with `git tag vX.Y.Z && git push origin vX.Y.Z`.
3. Review the tagged commit before approving the signing jobs. GoReleaser
   builds without publishing. Both native jobs verify the final archives.
   Approve the release environment only after both pass. The publisher
   checks all uploaded digests before making the new draft public. Existing
   releases and drafts block publication.

## Post-release (same day, in this order)

1. **In-repo formula** — `Formula/wheretoken.rb` is a source build. Compute
   the new tarball hash, then update `url` and `sha256`:

   ```bash
   curl -fsSL https://github.com/rainhuang0220/whereToken/archive/refs/tags/vX.Y.Z.tar.gz -o source.tar.gz && shasum -a 256 source.tar.gz
   ```

   Never invent a checksum.
2. **Tap formula** — `rainhuang0220/homebrew-wheretoken` is a separate repo
   with a *binary* formula. Goreleaser has no `brews:` section, so this is a
   manual step: pull `checksums.txt` from the new release and update the
   `url`/`sha256` pairs for `wheretoken_{darwin,linux}_{amd64,arm64}.tar.gz`:

   ```bash
   curl -fsSL https://github.com/rainhuang0220/whereToken/releases/download/vX.Y.Z/checksums.txt
   ```

   Until the tap is bumped, brew users stay on the old version and
   `wheretoken update` (which defers to `brew upgrade` under
   `/Cellar/wheretoken/`) is a no-op for them.
3. **npm wrapper** — verify the postinstall URL for the prepared package
   version under `releases/download/v<pkg.version>`. The wrapper is
   unpublished. Keep `npm publish` out of the release workflow unless
   the registry owner explicitly enables that channel.
4. **Site** — the `site/index.html` download button is version-free
   ("Download CLI") with `href` on `releases/latest`; confirm it still is,
   no edit needed.
5. **Pages smoke** — pushes to `main` touching `site/`/`web/` deploy via
   `.github/workflows/pages.yml`. After the deploy, load the site, `/demo/`,
   and the custom domain if one is configured (Pages custom domains are set
   repo-side, unmanaged by CI).
6. **Public profile (maintainer only, optional the same day)** — rebuild from the release binary **without `--offline`**, then gate it:

   ```bash
   wheretoken profile build ./public-profile
   wheretoken profile validate ./public-profile --production
   ```

   Do not publish a HOME scan from CI. Do not use `--offline` for the production snapshot. `--offline` is for fixtures and tests.

7. **Dogfood the release binary** (per platform you can reach):

   ```bash
   curl -sLO https://github.com/rainhuang0220/whereToken/releases/download/vX.Y.Z/wheretoken_darwin_arm64.tar.gz
   curl -sLO https://github.com/rainhuang0220/whereToken/releases/download/vX.Y.Z/checksums.txt
   shasum -a 256 -c checksums.txt --ignore-missing
   tar xzf wheretoken_darwin_arm64.tar.gz
   ./wheretoken --version   # must print: wheretoken X.Y.Z
   ./wheretoken             # runs against your real ledger
   ```

   `--version` alone is not enough — the terminal KPI is the product surface
   that once shipped stale while the web dashboard passed. Assert it on the
   unpacked binary (web tests never cover the CLI renderer):

   ```bash
   out="$(./wheretoken --quiet)"
   echo "$out" | grep -q '用户画像'                  # bottom-right KPI cell
   ! echo "$out" | grep -q '排名'                   # rank is gone from the report
   ! echo "$out" | grep -q '社区排名暂不可用'        # and so is its note
   echo "$out" | grep -Eq '\$[0-9]{1,3}(,[0-9]{3})*\.[0-9]{2}'   # 2-dec grouped estimate (when priced)
   ```

   `bash scripts/verify-cli.sh` makes the same assertions against a fresh
   `go build` of `./cmd/wheretoken`, so CI gates catch this before the tag;
   the dogfood catches a packaging drift after it.

Stop if any check fails. Do not delete failing tests to ship.
