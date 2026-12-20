# Newsprint rendering

Open `?palette=newsprint` for Press, or `?palette=newsprint&paper=classic`
for the original renderer. The classic choice stays in the URL across
filter changes and reloads. Neither link changes the owner's palette.

On desktop, drag a corner inward at least 12 CSS pixels to curl it. Short
pulls spring back. Deep folds stay put. To fold in half, pull from the
outer 10 pixels of either side, near the middle of the document, across
to the opposite edge. Pull the flap back, click it, or press Escape to
reopen it. Tab also restores the page before keyboard navigation.

In Press a crease is left only after a flap closes completely and then
opens again. A short pull, a quick flick below the closing threshold or a
cancelled gesture leaves the paper unchanged. Marks stay on the document
through filtering, palette changes and resizing. Reloading clears them.

The native document owns layout, text, input, scrolling, and accessibility.
A fine-pointer desktop with motion enabled renders a `PressSheet` or the
original `PaperFoldSheet` using Three.js in a dedicated Worker. Its UVs
cover the full report, from the header through the technical details.

The controller captures transparent ink in short, cancellable tasks using the
locked html2canvas parser and painter. It sends the capture as an ImageBitmap
along with the document revision, dimensions, DPR, and presentation key.
The Worker retains a cache of scanned stock maps, builds the matching mesh,
uploads the ink, and draws on a detached OffscreenCanvas. The controller
publishes a completed bitmap before paint only if the document, texture, and
mesh still match. Native HTML remains visible during every update.

Press uses one transparent grain plate for both live text and curved print.
Headlines and small type use one pass of fibre displacement and ink spread.
Smaller type uses a slightly shorter displacement and repeats the scan
across wide rows. Filters cover individual text groups so the fixed tooltip stays
in viewport coordinates. Pointer motion translates a light layer without
taking a new snapshot. During a fold the worker draws
only the lifted sheet, shadow and exposed desk over the native document.
Once the fold locks, its bitmap and clipped hit area scroll with the page.
The worker prepares the next crease's light and shadow while the flap
is closed. The last part of the turn fades back into native type and the
prepared impression is applied as the sheet lands. Classic still switches
the whole viewport to its optical print during a fold and retains pressure
marks in the same tab across reloads until the palette changes.

Rendering sleeps at rest. Mobile, reduced motion, coarse pointers, and
unavailable Worker WebGL use the same native page and static paper tile.
Cobalt and Magenta do not request the physical renderer.

## Build and verify

```bash
npm --prefix profile-paper ci
# Only needed after changing the grain generator or source scan
go run ./scripts/gennewsprint -press-only
npm --prefix profile-paper run build
go run ./scripts/syncprofileassets -dir public-profile
go run ./scripts/syncprofileassets -dir docs/media/public-profile-demo
node --test profile-paper/test/*.test.js
go test ./internal/profilewebembed ./internal/publicprofile
python3 scripts/profile_pages_test.py
npm --prefix profile-e2e test
```

On Linux, run `WT_LINUX_DESKTOP=1 xvfb-run -a npm --prefix profile-e2e test`
to give Firefox a desktop pointer. The build writes hashed controller and
Worker assets and refreshes the shell references. Both generated public
bundles must use the same embedded assets. `scripts/syncprofileassets` can
regenerate a bundle from its existing sanitized snapshot.
